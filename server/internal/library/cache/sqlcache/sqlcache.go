// Package sqlcache 用业务数据库充当缓存驱动（MySQL / PostgreSQL）。
// 定位：没有 Redis 时的临时方案，性能远低于 Redis，不要用于高并发或集群部署。
package sqlcache

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/util/gconv"
)

// ScanReport SQL 缓存扫描报告；迁移工具据此识别无法迁移的记录。
type ScanReport struct {
	Valid     int `json:"valid"`
	Legacy    int `json:"legacy"`
	Corrupted int `json:"corrupted"`
	Expired   int `json:"expired"`
}

// SnapshotEntry 只读快照中的单条缓存记录；ExpireAtMilli 为 0 表示永不过期。
type SnapshotEntry struct {
	Key           string
	Value         any
	ExpireAtMilli int64
}

const cacheTable = "hg_sys_cache"

// Adapter 基于 SQL 表的缓存驱动，按数据库方言选择 upsert 语法。
type Adapter struct {
	db       gdb.DB
	dialect  string
	keyLocks sync.Map
}

// New 用当前数据库连接构造缓存适配器。
func New(db gdb.DB) gcache.Adapter {
	dialect := db.GetConfig().Type
	if dialect != "mysql" && dialect != "pgsql" {
		panic(fmt.Sprintf("sql cache 暂不支持的数据库类型: %v，请使用 redis 或 mysql/pgsql", dialect))
	}
	return &Adapter{db: db, dialect: dialect}
}

func (a *Adapter) keyLock(key string) *sync.Mutex {
	actual, _ := a.keyLocks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// TableExists 以只读元数据查询判断缓存表是否存在；dry-run 可安全调用。
func (a *Adapter) TableExists(ctx context.Context) (bool, error) {
	var query string
	if a.dialect == "mysql" {
		query = "SELECT COUNT(1) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?"
	} else {
		query = "SELECT COUNT(1) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = CURRENT_SCHEMA() AND TABLE_NAME = ?"
	}
	count, err := a.db.GetValue(ctx, query, cacheTable)
	if err != nil {
		return false, err
	}
	return count.Int() > 0, nil
}

// EnsureTable 创建缓存表（幂等），启动阶段调用。
func (a *Adapter) EnsureTable(ctx context.Context) error {
	var ddl string
	if a.dialect == "mysql" {
		ddl = "CREATE TABLE IF NOT EXISTS `" + cacheTable + "` (" +
			"`cache_key` varchar(512) NOT NULL," +
			"`cache_value` longtext NOT NULL," +
			"`expire_at` bigint(20) NOT NULL DEFAULT 0," +
			"PRIMARY KEY (`cache_key`)" +
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='系统缓存（SQL 适配器）'"
	} else {
		ddl = "CREATE TABLE IF NOT EXISTS " + cacheTable + " (" +
			"cache_key VARCHAR(512) PRIMARY KEY," +
			"cache_value TEXT NOT NULL," +
			"expire_at BIGINT NOT NULL DEFAULT 0" +
			")"
	}
	_, err := a.db.Exec(ctx, ddl)
	return err
}

// upsertSQL 返回当前方言的“存在则更新”语句。
func (a *Adapter) upsertSQL() string {
	if a.dialect == "mysql" {
		return "INSERT INTO " + cacheTable + "(cache_key, cache_value, expire_at) VALUES(?,?,?) " +
			"ON DUPLICATE KEY UPDATE cache_value=VALUES(cache_value), expire_at=VALUES(expire_at)"
	}
	return "INSERT INTO " + cacheTable + "(cache_key, cache_value, expire_at) VALUES(?,?,?) " +
		"ON CONFLICT (cache_key) DO UPDATE SET cache_value=excluded.cache_value, expire_at=excluded.expire_at"
}

// Set 写入缓存。duration 小于 0 或值为空时删除；0 表示不过期。
func (a *Adapter) Set(ctx context.Context, key any, value any, duration time.Duration) error {
	cacheKey := gconv.String(key)
	if value == nil || duration < 0 {
		_, err := a.Remove(ctx, cacheKey)
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	expireAt := expireAtFromDuration(duration)
	_, err = a.db.Exec(ctx, a.upsertSQL(), cacheKey, string(raw), expireAt)
	return err
}

// SetWithExpire 按绝对到期时间写入缓存；零值 expireAt 表示永不过期。
// 已到期时间按删除处理，语义与 Set 的负 duration 一致。
func (a *Adapter) SetWithExpire(ctx context.Context, key any, value any, expireAt time.Time) error {
	cacheKey, err := normalizeKey(key)
	if err != nil {
		return err
	}
	if value == nil || !expireAt.IsZero() && !expireAt.After(time.Now()) {
		_, err = a.Remove(ctx, cacheKey)
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	expireAtSeconds := int64(0)
	if !expireAt.IsZero() {
		expireAtSeconds = expireAt.Unix()
	}
	_, err = a.db.Exec(ctx, a.upsertSQL(), cacheKey, string(raw), expireAtSeconds)
	return err
}

// SetMap 批量写入，过期时间相同。
func (a *Adapter) SetMap(ctx context.Context, data map[any]any, duration time.Duration) error {
	for k, v := range data {
		if err := a.Set(ctx, k, v, duration); err != nil {
			return err
		}
	}
	return nil
}

// SetIfNotExist 键不存在时才写入，使用数据库唯一键实现跨实例原子性。
func (a *Adapter) SetIfNotExist(ctx context.Context, key any, value any, duration time.Duration) (bool, error) {
	cacheKey := gconv.String(key)
	if value == nil || duration < 0 {
		return false, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	expireAt := expireAtFromDuration(duration)
	// 过期残留行不应阻止新值写入；无条件删除会删掉另一个实例刚写入的新值。
	if _, err = a.db.Exec(ctx, "DELETE FROM "+cacheTable+" WHERE cache_key=? AND expire_at>0 AND expire_at<=?", cacheKey, time.Now().Unix()); err != nil {
		return false, err
	}
	var sql string
	if a.dialect == "mysql" {
		sql = "INSERT IGNORE INTO " + cacheTable + "(cache_key, cache_value, expire_at) VALUES(?,?,?)"
	} else {
		sql = "INSERT INTO " + cacheTable + "(cache_key, cache_value, expire_at) VALUES(?,?,?) ON CONFLICT (cache_key) DO NOTHING"
	}
	result, err := a.db.Exec(ctx, sql, cacheKey, string(raw), expireAt)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// SetIfNotExistFunc 键不存在时执行函数并写入。回调在缓存锁外执行。
func (a *Adapter) SetIfNotExistFunc(ctx context.Context, key any, f gcache.Func, duration time.Duration) (bool, error) {
	cacheKey := gconv.String(key)
	found, err := a.Get(ctx, cacheKey)
	if err != nil {
		return false, err
	}
	if found != nil && !found.IsNil() {
		return false, nil
	}
	value, err := f(ctx)
	if err != nil {
		return false, err
	}
	if value == nil {
		return false, nil
	}
	return a.SetIfNotExist(ctx, cacheKey, value, duration)
}

// SetIfNotExistFuncLock 按 key 防止本进程重复执行回调，最终写入仍使用数据库唯一键保证跨实例原子性。
func (a *Adapter) SetIfNotExistFuncLock(ctx context.Context, key any, f gcache.Func, duration time.Duration) (bool, error) {
	cacheKey := gconv.String(key)
	lock := a.keyLock(cacheKey)
	lock.Lock()
	defer lock.Unlock()

	found, err := a.Get(ctx, cacheKey)
	if err != nil {
		return false, err
	}
	if found != nil && !found.IsNil() {
		return false, nil
	}
	value, err := f(ctx)
	if err != nil {
		return false, err
	}
	if value == nil {
		return false, nil
	}
	return a.SetIfNotExist(ctx, cacheKey, value, duration)
}

// Get 读取缓存。过期数据会删掉并当作未命中。
func (a *Adapter) Get(ctx context.Context, key any) (*gvar.Var, error) {
	cacheKey, err := normalizeKey(key)
	if err != nil {
		return nil, err
	}
	one, err := a.db.GetOne(ctx, "SELECT cache_value, expire_at FROM "+cacheTable+" WHERE cache_key=?", cacheKey)
	if err != nil || one.IsEmpty() {
		return gvar.New(nil), err
	}
	expireAt := one["expire_at"].Int64()
	if expireAt > 0 && expireAt <= time.Now().Unix() {
		// 保留读取后被并发刷新为有效值的记录。
		_, _ = a.db.Exec(ctx, "DELETE FROM "+cacheTable+" WHERE cache_key=? AND expire_at=?", cacheKey, expireAt)
		return gvar.New(nil), nil
	}
	decoded, err := decodeCacheValue(one["cache_value"].String())
	if err != nil {
		return nil, err
	}
	return gvar.New(decoded), nil
}

// GetWithExpire 只读返回原始值和绝对到期时间；零值 ExpiresAt 表示永不过期。
// 已过期记录仍返回其真实到期时间，调用方决定是否清理。
func (a *Adapter) GetWithExpire(ctx context.Context, key any) (*gvar.Var, time.Time, error) {
	cacheKey, err := normalizeKey(key)
	if err != nil {
		return nil, time.Time{}, err
	}
	one, err := a.db.GetOne(ctx, "SELECT cache_value, expire_at FROM "+cacheTable+" WHERE cache_key=?", cacheKey)
	if err != nil || one.IsEmpty() {
		return gvar.New(nil), time.Time{}, err
	}
	expiresAt := time.Time{}
	if expireAt := one["expire_at"].Int64(); expireAt > 0 {
		expiresAt = time.Unix(expireAt, 0)
	}
	decoded, err := decodeCacheValue(one["cache_value"].String())
	if err != nil {
		return nil, expiresAt, err
	}
	return gvar.New(decoded), expiresAt, nil
}

func normalizeKey(raw any) (string, error) {
	key := gconv.String(raw)
	if key == "" {
		return "", fmt.Errorf("cache key is empty")
	}
	return key, nil
}

func expireAtFromDuration(duration time.Duration) int64 {
	if duration <= 0 {
		return 0
	}
	now := time.Now()
	expireAt := now.Add(duration).Unix()
	if expireAt <= now.Unix() {
		expireAt = now.Unix() + 1
	}
	return expireAt
}

func escapeLikePrefix(prefix string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(prefix)
}

func decodeCacheValue(raw string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	if decoded == nil {
		return nil, nil
	}
	return decoded, nil
}

// GetOrSet 读到就返回，没有则原子写入；跨实例竞争时返回最终实际值。
func (a *Adapter) GetOrSet(ctx context.Context, key any, value any, duration time.Duration) (*gvar.Var, error) {
	v, err := a.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if v != nil && !v.IsNil() {
		return v, nil
	}
	written, err := a.SetIfNotExist(ctx, key, value, duration)
	if err != nil {
		return nil, err
	}
	if written {
		return gvar.New(value), nil
	}
	return a.Get(ctx, key)
}

// GetOrSetFunc 没有缓存时执行函数并写入。回调在缓存锁外执行。
func (a *Adapter) GetOrSetFunc(ctx context.Context, key any, f gcache.Func, duration time.Duration) (*gvar.Var, error) {
	cacheKey := gconv.String(key)
	v, err := a.Get(ctx, cacheKey)
	if err != nil {
		return nil, err
	}
	if v != nil && !v.IsNil() {
		return v, nil
	}
	value, err := f(ctx)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	written, err := a.SetIfNotExist(ctx, cacheKey, value, duration)
	if err != nil {
		return nil, err
	}
	if written {
		return gvar.New(value), nil
	}
	return a.Get(ctx, cacheKey)
}

// GetOrSetFuncLock 按 key 防止本进程重复计算，数据库唯一键保证跨实例不覆盖。
func (a *Adapter) GetOrSetFuncLock(ctx context.Context, key any, f gcache.Func, duration time.Duration) (*gvar.Var, error) {
	cacheKey := gconv.String(key)
	lock := a.keyLock(cacheKey)
	lock.Lock()
	defer lock.Unlock()

	v, err := a.Get(ctx, cacheKey)
	if err != nil {
		return nil, err
	}
	if v != nil && !v.IsNil() {
		return v, nil
	}
	value, err := f(ctx)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	written, err := a.SetIfNotExist(ctx, cacheKey, value, duration)
	if err != nil {
		return nil, err
	}
	if written {
		return gvar.New(value), nil
	}
	return a.Get(ctx, cacheKey)
}

// Contains 判断键是否存在且未过期。
func (a *Adapter) Contains(ctx context.Context, key any) (bool, error) {
	v, err := a.Get(ctx, key)
	if err != nil || v == nil {
		return false, err
	}
	return !v.IsNil(), nil
}

// Size 返回未过期记录数。
func (a *Adapter) Size(ctx context.Context) (int, error) {
	v, err := a.db.GetValue(ctx, "SELECT COUNT(1) FROM "+cacheTable+" WHERE expire_at=0 OR expire_at>?", time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return v.Int(), nil
}

// Data 返回全部未过期的键值。
func (a *Adapter) Data(ctx context.Context) (map[any]any, error) {
	keys, err := a.Keys(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[any]any, len(keys))
	for _, key := range keys {
		v, err := a.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		out[key] = v.Val()
	}
	return out, nil
}

// Keys 返回全部未过期的键。
func (a *Adapter) Keys(ctx context.Context) ([]any, error) {
	keys, err := a.KeysByPrefix(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]any, len(keys))
	for i, key := range keys {
		out[i] = key
	}
	return out, nil
}

// KeysByPrefix 使用主键范围查询按前缀枚举，避免扫描整个缓存表。
func (a *Adapter) KeysByPrefix(ctx context.Context, prefix string) ([]string, error) {
	query := "SELECT cache_key FROM " + cacheTable + " WHERE (expire_at=0 OR expire_at>?)"
	args := []any{time.Now().Unix()}
	if prefix != "" {
		query += " AND cache_key LIKE ? ESCAPE '!'"
		pattern := escapeLikePrefix(prefix) + "%"
		args = append(args, pattern)
	}
	all, err := a.db.GetAll(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(all))
	for _, row := range all {
		keys = append(keys, row["cache_key"].String())
	}
	return keys, nil
}

// Values 返回全部未过期的值。
func (a *Adapter) Values(ctx context.Context) ([]any, error) {
	data, err := a.Data(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(data))
	for _, v := range data {
		out = append(out, v)
	}
	return out, nil
}

// Update 只更新已存在的值，并保留原始过期时间。
func (a *Adapter) Update(ctx context.Context, key any, value any) (*gvar.Var, bool, error) {
	cacheKey := gconv.String(key)
	lock := a.keyLock(cacheKey)
	lock.Lock()
	defer lock.Unlock()

	now := time.Now().Unix()
	one, err := a.db.GetOne(ctx, "SELECT cache_value, expire_at FROM "+cacheTable+" WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", cacheKey, now)
	if err != nil {
		return nil, false, err
	}
	if one.IsEmpty() {
		return nil, false, nil
	}
	var decoded any
	if err = json.Unmarshal([]byte(one["cache_value"].String()), &decoded); err != nil {
		return nil, false, err
	}
	old := gvar.New(decoded)
	if value == nil {
		result, deleteErr := a.db.Exec(ctx, "DELETE FROM "+cacheTable+" WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", cacheKey, now)
		if deleteErr != nil {
			return old, false, deleteErr
		}
		affected, affectedErr := result.RowsAffected()
		return old, affected == 1, affectedErr
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false, err
	}
	expireAt := one["expire_at"].Int64()
	result, err := a.db.Exec(ctx, "UPDATE "+cacheTable+" SET cache_value=?, expire_at=? WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", string(raw), expireAt, cacheKey, now)
	if err != nil {
		return old, false, err
	}
	affected, err := result.RowsAffected()
	return old, affected == 1, err
}

// UpdateExpire 修改已存在键的过期时间，返回修改前的剩余时间。
func (a *Adapter) UpdateExpire(ctx context.Context, key any, duration time.Duration) (time.Duration, error) {
	cacheKey := gconv.String(key)
	lock := a.keyLock(cacheKey)
	lock.Lock()
	defer lock.Unlock()

	now := time.Now().Unix()
	one, err := a.db.GetOne(ctx, "SELECT expire_at FROM "+cacheTable+" WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", cacheKey, now)
	if err != nil {
		return 0, err
	}
	if one.IsEmpty() {
		return -1, nil
	}
	oldExpireAt := one["expire_at"].Int64()
	oldDuration := time.Duration(0)
	if oldExpireAt > 0 {
		oldDuration = time.Until(time.Unix(oldExpireAt, 0))
		if oldDuration <= 0 {
			return -1, nil
		}
	}
	if duration < 0 {
		result, deleteErr := a.db.Exec(ctx, "DELETE FROM "+cacheTable+" WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", cacheKey, now)
		if deleteErr != nil {
			return oldDuration, deleteErr
		}
		affected, affectedErr := result.RowsAffected()
		if affectedErr != nil {
			return oldDuration, affectedErr
		}
		if affected != 1 {
			return -1, nil
		}
		return oldDuration, nil
	}
	newExpireAt := expireAtFromDuration(duration)
	result, err := a.db.Exec(ctx, "UPDATE "+cacheTable+" SET expire_at=? WHERE cache_key=? AND (expire_at=0 OR expire_at>?)", newExpireAt, cacheKey, now)
	if err != nil {
		return oldDuration, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return oldDuration, err
	}
	if affected != 1 {
		return -1, nil
	}
	return oldDuration, nil
}

// Snapshot 返回只读的未过期缓存快照，供迁移等场景使用。
// 扫描不删除过期行；prefixes 为空表示全部。
func (a *Adapter) Snapshot(ctx context.Context, prefixes []string) ([]SnapshotEntry, *ScanReport, error) {
	report := &ScanReport{}
	query := "SELECT cache_key, cache_value, expire_at FROM " + cacheTable + " WHERE (expire_at=0 OR expire_at>?)"
	args := []any{time.Now().Unix()}
	if len(prefixes) > 0 {
		conditions := make([]string, 0, len(prefixes))
		for _, prefix := range prefixes {
			conditions = append(conditions, "cache_key LIKE ? ESCAPE '!'")
			args = append(args, escapeLikePrefix(prefix)+"%")
		}
		query += " AND (" + strings.Join(conditions, " OR ") + ")"
	}
	all, err := a.db.GetAll(ctx, query, args...)
	if err != nil {
		return nil, report, err
	}
	snapshot := make([]SnapshotEntry, 0, len(all))
	for _, row := range all {
		cacheKey := row["cache_key"].String()
		value, err := decodeCacheValue(row["cache_value"].String())
		if err != nil {
			report.Corrupted++
			continue
		}
		entry := SnapshotEntry{Key: cacheKey, Value: value}
		if expireAt := row["expire_at"].Int64(); expireAt > 0 {
			entry.ExpireAtMilli = time.Unix(expireAt, 0).UnixMilli()
		}
		snapshot = append(snapshot, entry)
		report.Valid++
	}
	return snapshot, report, nil
}

// GetExpire 返回剩余过期时间。0 表示不过期，-1 表示不存在或已过期。
func (a *Adapter) GetExpire(ctx context.Context, key any) (time.Duration, error) {
	one, err := a.db.GetOne(ctx, "SELECT expire_at FROM "+cacheTable+" WHERE cache_key=?", gconv.String(key))
	if err != nil || one.IsEmpty() {
		return -1, err
	}
	expireAt := one["expire_at"].Int64()
	if expireAt == 0 {
		return 0, nil
	}
	remain := time.Until(time.Unix(expireAt, 0))
	if remain <= 0 {
		return -1, nil
	}
	return remain, nil
}

// Take 在同一事务中锁定并删除一次性缓存，只有提交成功的调用方可以使用它。
func (a *Adapter) Take(ctx context.Context, key string) (*gvar.Var, error) {
	var value *gvar.Var
	err := a.db.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		row, err := tx.GetOne("SELECT cache_value, expire_at FROM "+cacheTable+" WHERE cache_key=? FOR UPDATE", key)
		if err != nil || row.IsEmpty() {
			return err
		}
		if _, err = tx.Exec("DELETE FROM "+cacheTable+" WHERE cache_key=?", key); err != nil {
			return err
		}
		if expiry := row["expire_at"].Int64(); expiry > 0 && expiry <= time.Now().Unix() {
			return nil
		}
		decoded, err := decodeCacheValue(row["cache_value"].String())
		if err != nil {
			return err
		}
		value = gvar.New(decoded)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return value, nil
}

// Remove 删除指定键，返回最后一个键删除前的值。
func (a *Adapter) Remove(ctx context.Context, keys ...any) (*gvar.Var, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	last, err := a.Get(ctx, keys[len(keys)-1])
	if err != nil {
		return nil, err
	}
	placeholders := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for _, key := range keys {
		cacheKey, err := normalizeKey(key)
		if err != nil {
			return nil, err
		}
		placeholders = append(placeholders, "?")
		args = append(args, cacheKey)
	}
	_, err = a.db.Exec(ctx, "DELETE FROM "+cacheTable+" WHERE cache_key IN ("+strings.Join(placeholders, ",")+")", args...)
	if err != nil {
		return nil, err
	}
	return last, nil
}

// Clear 清空缓存表。
func (a *Adapter) Clear(ctx context.Context) error {
	_, err := a.db.Exec(ctx, "DELETE FROM "+cacheTable)
	return err
}

// Close 数据库连接由框架管理，这里不关闭。
func (a *Adapter) Close(ctx context.Context) error { return nil }

// IsSupported 当前数据库类型是否受支持。
func IsSupported(dbType string) bool {
	return dbType == "mysql" || dbType == "pgsql"
}

var _ gcache.Adapter = (*Adapter)(nil)
