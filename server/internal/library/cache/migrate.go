// Package cache 提供缓存驱动之间的数据迁移能力。
//
// 使用场景：停服后把 file/sql/redis 的数据复制到另一个驱动。
// 这是离线工具，不做在线热迁移；只搬运“跨重启仍有意义”的键
// （登录令牌、会话、世代、撤销墓碑、分片上传进度）。
package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/os/gfile"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
)

// MigrateOptions 迁移选项。
//
// 安全约定：
//   - DryRun 全程只读，不写目标、不删源、不建表、不建目录、不清理过期数据；
//   - 默认保留源数据，且不覆盖目标同名键；
//   - 失效键会计入报告并跳过；损坏文件、无法反推 key 的旧格式文件一律视为迁移失败；
//   - 写入失败时回滚目标。删源中断先恢复并校验源，无法确认源完整时保留目标副本。
type MigrateOptions struct {
	DryRun       bool // 只扫描与校验，不写目标
	Overwrite    bool // 显式允许覆盖目标同名键；覆盖的键数会在报告中单列
	DeleteSource bool // 全部键写入且校验成功后才删除源键
}

// MigrateReport 迁移结果。
type MigrateReport struct {
	Scanned        int      // 源驱动扫描到的记录（含已过期、旧格式与损坏）
	Expired        int      // 已过期
	Existing       int      // 目标已存在且未覆盖（硬冲突，禁止切换）
	Overwritten    int      // 目标已存在且被显式覆盖（不算失败）
	Conflicts      int      // 目标已存在同名键总数（含被显式覆盖的键，仅用于统计）
	Planned        int      // dry-run 中计划迁移
	Copied         int      // 成功写入并校验
	DeletedSource  int      // 已收到删除成功响应的源键
	RestoredSource int      // 删除中断后已恢复并确认的源键（含删除回执丢失的键）
	RolledBack     int      // 失败后已回滚的目标键
	Failed         int      // 失败
	LegacyFiles    int      // file 旧格式，无法反推 key
	Corrupted      int      // 源数据损坏
	Errors         []string // 失败明细
}

// HasBlockingFailures 是否存在阻止切换驱动的失败。
// 显式覆盖（Overwritten）是合法操作，不算冲突失败；只有未覆盖的同名键
// （Existing）和写入/校验失败（Failed）才禁止切换。
func (r *MigrateReport) HasBlockingFailures() bool {
	return r.Failed > 0 || r.Existing > 0
}

// migratablePrefixes 是必须成组迁移的命名空间。
//
// token_revoked（撤销墓碑）和 token_global_epoch（全局世代）决定已注销/已踢出的
// token 能否复活，必须和 token/token_session/token_epoch 一起完整迁移；
// 不允许只迁其中一部分，否则被踢账号可能重新登录。
var migratablePrefixes = []string{
	consts.CacheToken + ":",
	consts.CacheTokenBind + ":",
	consts.CacheTokenSession + ":",
	consts.CacheTokenEpoch + ":",
	consts.CacheTokenGlobalEpoch + ":",
	consts.CacheTokenRevoked + ":",
	consts.CacheMultipartUpload + ":",
}

// snapshotItem 迁移核心使用的只读快照条目。
// ExpireAt 为零值表示永不过期；非零表示绝对到期时间。
type snapshotItem struct {
	Key      string
	Value    any
	ExpireAt time.Time
}

// destinationBackup 保存被覆盖键的原始值与绝对到期时间。
type destinationBackup struct {
	value    any
	expireAt time.Time
}

type plannedItem struct {
	item snapshotItem
	old  *destinationBackup
}

// noExpirySentinel GoFrame 内存适配器对“永不过期”使用极大到期时间戳
// （9223372036854 毫秒，约 292 年）。Redis 的 GetExpire 用 0 表示永久，
// -1 表示不存在/已过期，因此这里只对非 Redis 适配器的极大 TTL 做转换。
const noExpirySentinel = 100 * 365 * 24 * time.Hour

const redisSnapshotScript = `
local value = redis.call('GET', KEYS[1])
local ttl = redis.call('PTTL', KEYS[1])
return {value, ttl}
`

// readRedisSnapshot 在 Redis 服务端原子读取值和 PTTL，避免 Get 与 GetExpire
// 之间的竞态导致撤销墓碑或全局世代被漏迁移。
func readRedisSnapshot(ctx context.Context, key string) (value any, expireAt time.Time, exists bool, err error) {
	now := time.Now()
	result, err := g.Redis().GroupScript().Eval(ctx, redisSnapshotScript, 1, []string{key}, []interface{}{})
	if err != nil {
		return nil, time.Time{}, false, err
	}
	values := result.Interfaces()
	if len(values) != 2 {
		return nil, time.Time{}, false, fmt.Errorf("redis 快照返回值异常")
	}
	if values[0] == nil {
		return nil, time.Time{}, false, nil
	}
	ttl, err := strconv.ParseInt(fmt.Sprint(values[1]), 10, 64)
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("解析 Redis PTTL 失败: %w", err)
	}
	if ttl == -2 {
		return nil, time.Time{}, false, nil
	}
	if ttl < -1 {
		return nil, time.Time{}, false, fmt.Errorf("Redis PTTL 无效: %d", ttl)
	}
	if ttl >= 0 {
		expireAt = now.Add(time.Duration(ttl) * time.Millisecond)
	}
	if raw, ok := values[0].([]byte); ok {
		value = string(raw)
	} else {
		value = values[0]
	}
	return value, expireAt, true, nil
}

// sourceSnapshot 从适配器只读枚举可迁移键；整个过程不修改源数据。
func sourceSnapshot(ctx context.Context, adapter gcache.Adapter, mode string) ([]snapshotItem, *MigrateReport, error) {
	report := &MigrateReport{}
	var items []snapshotItem

	switch typed := adapter.(type) {
	case *file.AdapterFile:
		entries, scan, err := typed.Snapshot(ctx, migratablePrefixes)
		if err != nil {
			return nil, report, fmt.Errorf("只读扫描 file 缓存失败: %w", err)
		}
		report.LegacyFiles = scan.Legacy
		report.Corrupted = scan.Corrupted
		report.Expired += scan.Expired
		report.Scanned = scan.Valid + scan.Expired + scan.Corrupted
		for _, entry := range entries {
			items = append(items, snapshotItem{
				Key:      entry.Key,
				Value:    entry.Value,
				ExpireAt: expireTimeFromMilli(entry.ExpireAtMilli),
			})
		}
	case *sqlcache.Adapter:
		entries, scan, err := typed.Snapshot(ctx, migratablePrefixes)
		if err != nil {
			return nil, report, fmt.Errorf("只读扫描 sql 缓存失败: %w", err)
		}
		report.Corrupted = scan.Corrupted
		report.Expired += scan.Expired
		report.Scanned = scan.Valid + scan.Expired + scan.Corrupted
		for _, entry := range entries {
			items = append(items, snapshotItem{
				Key:      entry.Key,
				Value:    entry.Value,
				ExpireAt: expireTimeFromMilli(entry.ExpireAtMilli),
			})
		}
	default:
		if mode != "redis" {
			return nil, report, fmt.Errorf("驱动 %q 不支持只读快照枚举，无法安全迁移", mode)
		}
		// Redis 用 SCAN 枚举，避免 KEYS * 阻塞实例；Get/GetExpire 均为只读。
		keys, err := migratableKeys(ctx, adapter, mode)
		if err != nil {
			return nil, report, fmt.Errorf("扫描 redis 缓存失败: %w", err)
		}
		report.Scanned = len(keys)
		_, atomicRedis := adapter.(*gcache.AdapterRedis)
		for _, key := range keys {
			if atomicRedis {
				value, expireAt, exists, err := readRedisSnapshot(ctx, key)
				if err != nil {
					report.addError(key, fmt.Errorf("读取 Redis 快照: %w", err))
					continue
				}
				if !exists {
					report.Expired++
					continue
				}
				items = append(items, snapshotItem{Key: key, Value: value, ExpireAt: expireAt})
				continue
			}

			// Custom Redis test doubles may not expose the concrete adapter.
			value, err := adapter.Get(ctx, key)
			if err != nil {
				report.addError(key, fmt.Errorf("读取源值: %w", err))
				continue
			}
			if value == nil || value.IsNil() {
				report.Expired++
				continue
			}
			now := time.Now()
			remain, err := adapter.GetExpire(ctx, key)
			if err != nil {
				report.addError(key, fmt.Errorf("读取有效期: %w", err))
				continue
			}
			expireAt, alive := ttlToExpireAt(now, remain)
			if !alive {
				report.Expired++
				continue
			}
			items = append(items, snapshotItem{Key: key, Value: value.Val(), ExpireAt: expireAt})
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return items, report, nil
}

// ttlToExpireAt 把 GetExpire 返回的剩余时间转换为绝对到期时间。
// now 必须在调用 GetExpire 前立即截取；Redis 的 0 表示永久，-1 表示过期。
func ttlToExpireAt(now time.Time, remain time.Duration) (time.Time, bool) {
	if remain < 0 {
		return time.Time{}, false
	}
	if remain == 0 {
		return time.Time{}, true
	}
	return now.Add(remain), true
}

// normalizeAdapterName 规范化并校验迁移驱动名。
func normalizeAdapterName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "sql", "pgsql":
		// sql 与 pgsql 是同一个适配器；两者互迁等同于同库自迁，必须拒绝。
		return "sql", nil
	case "redis", "file":
		return name, nil
	case "memory":
		return "", fmt.Errorf("memory 驱动属于当前进程，离线迁移命令无法读取另一个进程的内存；请先切 file/sql 或直接让用户重新登录")
	case "auto", "":
		return "", fmt.Errorf("迁移命令不接受 auto，请明确指定 file|redis|sql")
	default:
		return "", fmt.Errorf("不支持的缓存驱动: %v", name)
	}
}

// buildAdapter 按名称构造缓存适配器，供迁移命令使用。
// 所有路径都只读连接：不建表、不建缓存目录、不清理过期数据。
func buildAdapter(ctx context.Context, name string) (gcache.Adapter, string, error) {
	mode, err := normalizeAdapterName(name)
	if err != nil {
		return nil, "", err
	}
	switch mode {
	case "redis":
		if err := pingRedis(ctx); err != nil {
			return nil, "", fmt.Errorf("redis 不可用: %w", err)
		}
		return gcache.NewAdapterRedis(g.Redis()), "redis", nil
	case "sql":
		if !hasDatabaseConfig(ctx) {
			return nil, "", fmt.Errorf("sql 缓存需要配置 database.default.link")
		}
		dbType := g.DB().GetConfig().Type
		if !sqlcache.IsSupported(dbType) {
			return nil, "", fmt.Errorf("sql 缓存不支持当前数据库类型 %v", dbType)
		}
		a, ok := sqlcache.New(g.DB()).(*sqlcache.Adapter)
		if !ok {
			return nil, "", fmt.Errorf("创建 sql 缓存适配器失败")
		}
		exists, err := a.TableExists(ctx)
		if err != nil {
			return nil, "", fmt.Errorf("检查 sql 缓存表失败: %w", err)
		}
		if !exists {
			return nil, "", fmt.Errorf("sql 缓存表 hg_sys_cache 不存在；迁移工具不会自动建表，请先以目标驱动启动一次服务完成建表，或手工执行建表 SQL")
		}
		return a, "sql", nil
	case "file":
		dir := g.Cfg().MustGet(ctx, "cache.fileDir").String()
		if dir == "" {
			return nil, "", fmt.Errorf("cache.fileDir 未配置")
		}
		if !gfile.Exists(dir) {
			return nil, "", fmt.Errorf("缓存目录不存在: %s；迁移工具不会自动创建缓存源", dir)
		}
		return file.NewAdapterFile(dir), "file", nil
	}
	return nil, "", fmt.Errorf("不支持的缓存驱动: %v", name)
}

// Migrate 把 from 驱动的可迁移数据复制到 to 驱动。
func Migrate(ctx context.Context, from, to string, option MigrateOptions) (*MigrateReport, error) {
	srcMode, err := normalizeAdapterName(from)
	if err != nil {
		return nil, fmt.Errorf("源驱动无效: %w", err)
	}
	dstMode, err := normalizeAdapterName(to)
	if err != nil {
		return nil, fmt.Errorf("目标驱动无效: %w", err)
	}
	if srcMode == dstMode {
		return nil, fmt.Errorf("源驱动与目标驱动相同；不支持同库自迁（含 sql/pgsql 别名）: %q -> %q", from, to)
	}
	if option.DryRun && option.DeleteSource {
		return nil, fmt.Errorf("dry-run 不能同时删除源键")
	}

	src, _, err := buildAdapter(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("初始化源驱动失败: %w", err)
	}
	dst, _, err := buildAdapter(ctx, to)
	if err != nil {
		return nil, fmt.Errorf("初始化目标驱动失败: %w", err)
	}
	return migrateAdapters(ctx, src, srcMode, dst, dstMode, option)
}

// migrateAdapters 是可测试的迁移核心。
// 参数适配器由调用方构造；dry-run 与正式迁移都只通过只读快照读取源数据。
func migrateAdapters(ctx context.Context, src gcache.Adapter, srcMode string, dst gcache.Adapter, _ string, option MigrateOptions) (*MigrateReport, error) {
	if src == nil {
		return nil, fmt.Errorf("源适配器不能为空")
	}
	if dst == nil {
		return nil, fmt.Errorf("目标适配器不能为空")
	}

	items, report, err := sourceSnapshot(ctx, src, srcMode)
	if err != nil {
		return report, fmt.Errorf("扫描源驱动失败: %w", err)
	}

	// 旧格式/损坏文件说明源数据无法无损枚举，一律拒绝，不能只迁一部分令牌。
	if report.LegacyFiles > 0 || report.Corrupted > 0 {
		return report, fmt.Errorf("源缓存存在 %d 个无法反推 key 的旧格式文件和 %d 个损坏记录，禁止迁移；请先备份并修复源数据", report.LegacyFiles, report.Corrupted)
	}

	if report.Failed > 0 {
		return report, fmt.Errorf("读取源缓存快照失败 %d 项，未写入目标，请检查源驱动", report.Failed)
	}

	// 预检时一次读取目标旧值和到期时间。SQL 的普通 Contains 会清理过期行，预演不能调用它。
	plans := make([]plannedItem, 0, len(items))
	for _, item := range items {
		if !item.ExpireAt.IsZero() && !item.ExpireAt.After(time.Now()) {
			report.Expired++
			continue
		}
		old, err := backupDestination(ctx, dst, item.Key)
		if err != nil {
			report.addError(item.Key, fmt.Errorf("读取目标缓存: %w", err))
			continue
		}
		if old != nil {
			report.Conflicts++
			if !option.Overwrite {
				report.Existing++
				report.addError(item.Key, fmt.Errorf("目标已存在同名键，未启用覆盖"))
				continue
			}
		}
		plans = append(plans, plannedItem{item: item, old: old})
	}
	if n := report.Failed - report.Existing; n > 0 {
		return report, fmt.Errorf("目标缓存预检失败 %d 项，另有 %d 个同名键未覆盖，未写入目标，请检查目标驱动", n, report.Existing)
	}
	if report.Existing > 0 {
		return report, fmt.Errorf("目标存在 %d 个未覆盖的同名键冲突，禁止切换驱动，请核对后再决定是否覆盖", report.Existing)
	}
	report.Planned = len(plans)
	if option.DryRun {
		return report, nil
	}

	// attempted 包含所有尝试写入的键（含写入失败的那个）。即使 Set 返回错误，
	// 底层也可能已经部分写入，回滚必须覆盖这些键，否则目标会残留半迁移状态。
	attempted := make([]plannedItem, 0, len(plans))
	for _, plan := range plans {
		item := plan.item
		attempted = append(attempted, plan)
		if err := setWithAbsoluteExpiry(ctx, dst, item.Key, item.Value, item.ExpireAt); err != nil {
			report.addError(item.Key, fmt.Errorf("写入目标: %w", err))
			break
		}
		if err := verifyMigratedValue(ctx, dst, item.Key, item.Value, item.ExpireAt); err != nil {
			report.addError(item.Key, err)
			break
		}
		report.Copied++
		if plan.old != nil {
			report.Overwritten++
		}
	}

	if report.Failed > 0 {
		rollbackDestination(ctx, dst, attempted, report)
		return report, fmt.Errorf("迁移写入或校验失败，目标回滚 %d/%d 项，源数据未删除，禁止切换驱动", report.RolledBack, len(attempted))
	}
	if option.DeleteSource {
		for i, plan := range plans {
			if _, err := src.Remove(ctx, plan.item.Key); err != nil {
				report.addError(plan.item.Key, fmt.Errorf("删除源键: %w", err))
				// 删除可能已经生效但未收到响应，最后一次尝试也必须恢复。
				if !restoreSource(ctx, src, plans[:i+1], report) {
					return report, fmt.Errorf("删除源键失败且无法确认源完整，保留已校验的目标副本，请人工核对，禁止切换驱动")
				}
				rollbackDestination(ctx, dst, attempted, report)
				return report, fmt.Errorf("删除源键失败，已恢复源数据，目标回滚 %d/%d 项，禁止切换驱动", report.RolledBack, len(attempted))
			}
			report.DeletedSource++
		}
	}
	return report, nil
}

// 恢复使用独立的有限时长，避免原命令的超时导致所有补偿请求立即失败。
func restoreSource(ctx context.Context, src gcache.Adapter, attempted []plannedItem, report *MigrateReport) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	complete := true
	for _, plan := range attempted {
		item := plan.item
		if !item.ExpireAt.IsZero() && !item.ExpireAt.After(time.Now()) {
			continue
		}
		if err := restoreValue(ctx, src, item.Key, item.Value, item.ExpireAt); err != nil {
			report.addError(item.Key, fmt.Errorf("恢复源键失败: %w", err))
			complete = false
			continue
		}
		report.RestoredSource++
	}
	return complete
}

func rollbackDestination(ctx context.Context, dst gcache.Adapter, attempted []plannedItem, report *MigrateReport) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	for i := len(attempted) - 1; i >= 0; i-- {
		plan := attempted[i]
		var err error
		if plan.old != nil {
			err = restoreValue(ctx, dst, plan.item.Key, plan.old.value, plan.old.expireAt)
		} else {
			_, err = dst.Remove(ctx, plan.item.Key)
		}
		if err != nil {
			report.addError(plan.item.Key, fmt.Errorf("回滚目标失败: %w", err))
			continue
		}
		report.RolledBack++
	}
}

func restoreValue(ctx context.Context, adapter gcache.Adapter, key string, value any, expiry time.Time) error {
	if err := setWithAbsoluteExpiry(ctx, adapter, key, value, expiry); err != nil {
		return err
	}
	if !expiry.IsZero() && !expiry.After(time.Now()) {
		return nil
	}
	return verifyMigratedValue(ctx, adapter, key, value, expiry)
}

// backupDestination 保存被覆盖键的原始值与绝对到期时间。
func backupDestination(ctx context.Context, dst gcache.Adapter, key string) (*destinationBackup, error) {
	value, expireAt, err := readWithAbsoluteExpiry(ctx, dst, key)
	if err != nil {
		return nil, err
	}
	if value == nil || (!expireAt.IsZero() && !expireAt.After(time.Now())) {
		return nil, nil
	}
	return &destinationBackup{value: value, expireAt: expireAt}, nil
}

// readWithAbsoluteExpiry 只读读取值与绝对到期时间。
func readWithAbsoluteExpiry(ctx context.Context, adapter gcache.Adapter, key string) (any, time.Time, error) {
	if typed, ok := adapter.(interface {
		GetWithExpire(context.Context, any) (*gvar.Var, time.Time, error)
	}); ok {
		value, expireAt, err := typed.GetWithExpire(ctx, key)
		if err != nil {
			return nil, time.Time{}, err
		}
		if value == nil || value.IsNil() {
			return nil, time.Time{}, nil
		}
		return value.Val(), expireAt, nil
	}
	value, err := adapter.Get(ctx, key)
	if err != nil || value == nil || value.IsNil() {
		return nil, time.Time{}, err
	}
	// 在 GetExpire 之前取时间，避免 TTL 调用耗时导致到期时间被延后。
	now := time.Now()
	remain, err := adapter.GetExpire(ctx, key)
	if err != nil {
		return nil, time.Time{}, err
	}
	if remain < 0 {
		return nil, time.Time{}, nil
	}
	// Redis 的 GetExpire 用 0 表示永久；GoFrame 内存适配器用极大到期时间戳
	// 表示永久（约 292 年），统一转换为零值 time.Time。
	if remain == 0 {
		return value.Val(), time.Time{}, nil
	}
	if remain >= noExpirySentinel {
		return value.Val(), time.Time{}, nil
	}
	return value.Val(), now.Add(remain), nil
}

// setWithAbsoluteExpiry 按绝对到期时间写入目标，避免逐键 TTL 漂移。
func setWithAbsoluteExpiry(ctx context.Context, adapter gcache.Adapter, key string, value any, expireAt time.Time) error {
	if typed, ok := adapter.(interface {
		SetWithExpire(context.Context, any, any, time.Time) error
	}); ok {
		return typed.SetWithExpire(ctx, key, value, expireAt)
	}
	if _, redis := adapter.(*gcache.AdapterRedis); redis {
		// SQL/file 的 UseNumber 解码会产生 json.Number，Redis 客户端不支持直接写入该类型。
		// 保留十进制原文，不能转 float64 丢失大整数精度。
		if number, ok := value.(json.Number); ok {
			value = number.String()
		}
	}
	if expireAt.IsZero() {
		return adapter.Set(ctx, key, value, 0)
	}
	remain := time.Until(expireAt)
	if remain <= 0 {
		_, err := adapter.Remove(ctx, key)
		return err
	}
	return adapter.Set(ctx, key, value, remain)
}

func verifyMigratedValue(ctx context.Context, dst gcache.Adapter, key string, expected any, expectedExpireAt time.Time) error {
	actual, actualExpireAt, err := readWithAbsoluteExpiry(ctx, dst, key)
	if err != nil {
		return fmt.Errorf("%s 写后读取校验失败: %w", key, err)
	}
	if actual == nil {
		return fmt.Errorf("%s 写后读取为空", key)
	}
	if !equivalentValue(expected, actual) {
		return fmt.Errorf("%s 写后值不一致", key)
	}
	if expectedExpireAt.IsZero() {
		if !actualExpireAt.IsZero() {
			return fmt.Errorf("%s 应永久有效，目标到期时间为 %v", key, actualExpireAt)
		}
		return nil
	}
	if actualExpireAt.IsZero() {
		return fmt.Errorf("%s 应有到期时间，目标为永久有效", key)
	}
	// SQL 表按秒存储，允许截断误差；Redis 按剩余秒数写入，允许读取耗时带来的偏差。
	delta := actualExpireAt.Sub(expectedExpireAt)
	if delta < -2*time.Second || delta > 2*time.Second {
		return fmt.Errorf("%s 到期时间不一致：源 %v，目标 %v", key, expectedExpireAt, actualExpireAt)
	}
	return nil
}

func expireTimeFromMilli(milli int64) time.Time {
	if milli <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(milli)
}

// migratableKeys 按命名空间扫描，Redis 走 SCAN，避免 KEYS * 阻塞生产实例。
func migratableKeys(ctx context.Context, adapter gcache.Adapter, mode string) ([]string, error) {
	set := make(map[string]struct{})
	for _, prefix := range migratablePrefixes {
		keys, err := KeysByPrefix(ctx, adapter, mode, prefix)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			set[key] = struct{}{}
		}
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// decodeJSONUseNumber 用 UseNumber 解码 JSON，避免 float64 把
// 9007199254740993 与 9007199254740992 误判为相等。
func decodeJSONUseNumber(data []byte) (any, bool) {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil || !json.Valid(data) {
		return nil, false
	}
	return decoded, true
}

// equivalentValue 通过 JSON 规范化比较，兼容 file/redis/sql 对字符串与结构体的不同解码形态。
func equivalentValue(left, right any) bool {
	normalize := func(value any) any {
		if text, ok := value.(string); ok {
			if decoded, ok := decodeJSONUseNumber([]byte(text)); ok {
				return decoded
			}
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return value
		}
		if decoded, ok := decodeJSONUseNumber(raw); ok {
			return decoded
		}
		return value
	}
	return reflect.DeepEqual(normalize(left), normalize(right))
}

func (r *MigrateReport) addError(key string, err error) {
	r.Failed++
	r.Errors = append(r.Errors, fmt.Sprintf("%s: %v", key, err))
}

// Describe 输出迁移摘要；不把失败或冲突伪装成完整成功。
func (r *MigrateReport) Describe() string {
	msg := fmt.Sprintf(
		"扫描 %d，计划 %d，写入 %d，同名键 %d（未覆盖冲突 %d，已覆盖 %d），过期 %d，回滚 %d，删除源 %d，失败 %d",
		r.Scanned, r.Planned, r.Copied, r.Conflicts, r.Existing, r.Overwritten, r.Expired, r.RolledBack, r.DeletedSource, r.Failed,
	)
	if r.RestoredSource > 0 {
		msg += fmt.Sprintf("，恢复源 %d", r.RestoredSource)
	}
	if r.LegacyFiles > 0 || r.Corrupted > 0 {
		msg += fmt.Sprintf("，旧格式 %d，损坏 %d", r.LegacyFiles, r.Corrupted)
	}
	if r.HasBlockingFailures() {
		msg += "；不可切换驱动"
	}
	if len(r.Errors) > 0 {
		msg += "\n失败明细:\n  " + strings.Join(r.Errors, "\n  ")
	}
	return msg
}
