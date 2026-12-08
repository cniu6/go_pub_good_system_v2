// Package cache 提供缓存驱动之间的数据迁移能力。
//
// 使用场景：先用 file/memory 跑一段时间，再切换到 redis 或 sql。
// 迁移只搬运“跨重启仍有意义”的键（登录令牌、会话、上传进度等），
// 验证码、登录失败计数这类短命数据没有迁移价值，会被跳过。
package cache

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/os/gfile"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
)

// MigrateReport 迁移结果
type MigrateReport struct {
	Scanned int      // 源驱动扫描到的键
	Skipped int      // 因键类型无迁移价值而跳过
	Copied  int      // 成功写入目标驱动
	Failed  int      // 写入失败
	Errors  []string // 失败明细
}

// migratablePrefixes 需要迁移的键前缀。
// 令牌/会话/世代决定登录状态，上传进度决定断点续传，微信授权 state 有时效性但可迁移。
var migratablePrefixes = []string{
	consts.CacheToken + ":",
	consts.CacheTokenBind + ":",
	consts.CacheTokenSession + ":",
	consts.CacheTokenEpoch + ":",
	consts.CacheMultipartUpload + ":",
}

// buildAdapter 按名称构造缓存适配器，供迁移命令使用
func buildAdapter(ctx context.Context, name string) (gcache.Adapter, error) {
	switch name {
	case "redis":
		if _, err := g.Redis().Do(ctx, "PING"); err != nil {
			return nil, fmt.Errorf("redis 不可用: %w", err)
		}
		return gcache.NewAdapterRedis(g.Redis()), nil
	case "sql", "pgsql":
		if !sqlcache.IsSupported(g.DB().GetConfig().Type) {
			return nil, fmt.Errorf("sql 缓存不支持当前数据库类型 %v", g.DB().GetConfig().Type)
		}
		a := sqlcache.New(g.DB()).(*sqlcache.Adapter)
		if err := a.EnsureTable(ctx); err != nil {
			return nil, fmt.Errorf("初始化 SQL 缓存表失败: %w", err)
		}
		return a, nil
	case "file":
		dir := g.Cfg().MustGet(ctx, "cache.fileDir").String()
		if dir == "" {
			return nil, fmt.Errorf("cache.fileDir 未配置")
		}
		if !gfile.Exists(dir) {
			if err := gfile.Mkdir(dir); err != nil {
				return nil, err
			}
		}
		return file.NewAdapterFile(dir), nil
	case "memory":
		return gcache.NewAdapterMemory(), nil
	default:
		return nil, fmt.Errorf("不支持的缓存驱动: %v", name)
	}
}

// Migrate 把 from 驱动的可迁移数据复制到 to 驱动。dryRun 只统计不写入。
func Migrate(ctx context.Context, from, to string, dryRun bool) (*MigrateReport, error) {
	if from == to {
		return nil, fmt.Errorf("源驱动与目标驱动相同: %v", from)
	}
	src, err := buildAdapter(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("初始化源驱动失败: %w", err)
	}
	report := &MigrateReport{}

	keys, err := src.Keys(ctx)
	if err != nil {
		return nil, fmt.Errorf("扫描源驱动失败（该驱动可能不支持枚举）: %w", err)
	}
	report.Scanned = len(keys)

	var dst gcache.Adapter
	if !dryRun {
		dst, err = buildAdapter(ctx, to)
		if err != nil {
			return nil, fmt.Errorf("初始化目标驱动失败: %w", err)
		}
	}

	for _, raw := range keys {
		key := fmt.Sprint(raw)
		if !isMigratable(key) {
			report.Skipped++
			continue
		}
		value, err := src.Get(ctx, key)
		if err != nil || value == nil || value.IsNil() {
			continue
		}
		if dryRun {
			report.Copied++
			continue
		}
		// 保留剩余有效期；GetExpire 返回 -1 表示已过期，0 表示永不过期
		remain, err := src.GetExpire(ctx, key)
		if err != nil {
			report.Failed++
			report.Errors = append(report.Errors, fmt.Sprintf("%s 读取有效期失败: %v", key, err))
			continue
		}
		if remain < 0 {
			continue
		}
		if err = dst.Set(ctx, key, value.Val(), remain); err != nil {
			report.Failed++
			report.Errors = append(report.Errors, fmt.Sprintf("%s 写入失败: %v", key, err))
			continue
		}
		report.Copied++
	}
	return report, nil
}

// isMigratable 判断键是否值得迁移
func isMigratable(key string) bool {
	for _, prefix := range migratablePrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// Describe 输出迁移摘要
func (r *MigrateReport) Describe() string {
	msg := fmt.Sprintf("扫描 %d，跳过 %d，写入 %d，失败 %d", r.Scanned, r.Skipped, r.Copied, r.Failed)
	if len(r.Errors) > 0 {
		msg += "\n失败明细:\n  " + strings.Join(r.Errors, "\n  ")
	}
	return msg
}

// 编译期校验：迁移对象都实现了 gcache.Adapter
var _ gcache.Adapter = (*file.AdapterFile)(nil)
