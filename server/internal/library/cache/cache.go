// Package cache
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package cache

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/util/gmode"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
	"hotgo/utility/simple"
)

// cache 缓存驱动
var cache *gcache.Cache

// Mode 当前实际生效的缓存驱动
var mode = ""

// Instance 缓存实例
func Instance() *gcache.Cache {
	if cache == nil {
		panic("cache uninitialized.")
	}
	return cache
}

// Mode 返回当前生效的缓存驱动，供限速等模块判断是否需要回退
func Mode() string {
	return mode
}

// IsShared 是否为可跨实例共享的驱动
func IsShared() bool {
	return mode == "redis" || mode == "sql" || mode == "pgsql"
}

// prefixKeyLister 允许适配器高效按前缀枚举键。
type prefixKeyLister interface {
	KeysByPrefix(ctx context.Context, prefix string) ([]string, error)
}

// KeysByPrefix 统一按前缀枚举缓存键。
// Redis 使用 SCAN，避免 KEYS * 阻塞 Redis；SQL 走索引范围查询；其它驱动再退化为全量 Keys 过滤。
func KeysByPrefix(ctx context.Context, adapter gcache.Adapter, adapterMode, prefix string) ([]string, error) {
	if adapterMode == "redis" {
		// Test doubles and custom adapters may provide their own safe enumerator;
		// prefer it so migration does not reach global Redis state unexpectedly.
		if lister, ok := adapter.(prefixKeyLister); ok {
			return lister.KeysByPrefix(ctx, prefix)
		}
		var cursor uint64
		set := make(map[string]struct{})
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			next, batch, err := g.Redis().Scan(ctx, cursor, gredis.ScanOption{
				Match: prefix + "*",
				Count: 200,
			})
			if err != nil {
				return nil, err
			}
			for _, key := range batch {
				set[key] = struct{}{}
			}
			cursor = next
			if cursor == 0 {
				keys := make([]string, 0, len(set))
				for key := range set {
					keys = append(keys, key)
				}
				return keys, nil
			}
		}
	}

	if lister, ok := adapter.(prefixKeyLister); ok {
		return lister.KeysByPrefix(ctx, prefix)
	}

	raw, err := adapter.Keys(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(raw))
	for _, value := range raw {
		key := fmt.Sprint(value)
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// SetAdapter 在启动时初始化缓存。auto 仅在非生产、非集群环境允许回退内存。
// 失败返回错误，不发布半初始化实例；该方法不是运行时热切换接口。
func SetAdapter(ctx context.Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("初始化缓存失败，请检查缓存与数据库配置: %v", recovered)
		}
	}()
	adapter, resolved, err := resolveAdapter(ctx)
	if err != nil {
		return err
	}

	// SQL 缓存不能替代集群发布订阅与共享限速。
	if simple.IsCluster(ctx) && resolved != "redis" {
		return fmt.Errorf("集群模式必须使用 Redis，当前缓存驱动为 %q", resolved)
	}
	if hasDatabaseConfig(ctx) {
		g.DB().GetCache().SetAdapter(adapter)
	}
	cache = gcache.NewWithAdapter(adapter)
	mode = resolved
	g.Log().Infof(ctx, "cache adapter initialized: %s", resolved)
	return nil
}

// resolveAdapter 解析适配器，显式驱动连接失败时绝不自动改用另一份缓存状态。
func resolveAdapter(ctx context.Context) (gcache.Adapter, string, error) {
	value, err := g.Cfg().Get(ctx, "cache.adapter", "auto")
	if err != nil {
		return nil, "", err
	}
	name := strings.ToLower(strings.TrimSpace(value.String()))
	if simple.IsCluster(ctx) && name != "redis" && name != "auto" && name != "" {
		return nil, "", fmt.Errorf("集群模式要求 cache.adapter=redis 或可连接 Redis 的 auto")
	}
	switch name {
	case "auto", "", "redis":
		if err = pingRedis(ctx); err == nil {
			adapter := newRedisAdapterSafe()
			if adapter != nil {
				return adapter, "redis", nil
			}
			err = fmt.Errorf("Redis 适配器初始化失败")
		}
		production := gmode.IsProduct() || g.Cfg().MustGet(ctx, "system.mode").String() == "product"
		if name == "redis" || production || simple.IsCluster(ctx) {
			return nil, "", fmt.Errorf("Redis 不可用，拒绝切换到独立内存缓存: %w", err)
		}
		g.Log().Warning(ctx, "Redis 不可用，开发单实例使用内存缓存；服务重启后需要重新登录")
		return gcache.NewAdapterMemory(), "memory", nil
	case "pgsql", "sql":
		if !hasDatabaseConfig(ctx) {
			return nil, "", fmt.Errorf("SQL 缓存需要配置 database.default")
		}
		db := g.DB()
		if !sqlcache.IsSupported(db.GetConfig().Type) {
			return nil, "", fmt.Errorf("SQL 缓存仅支持 MySQL/PostgreSQL")
		}
		adapter := sqlcache.New(db).(*sqlcache.Adapter)
		if err = adapter.EnsureTable(ctx); err != nil {
			return nil, "", fmt.Errorf("初始化 SQL 缓存表失败: %w", err)
		}
		return adapter, "sql", nil
	case "file":
		value, err := g.Cfg().Get(ctx, "cache.fileDir")
		if err != nil {
			return nil, "", err
		}
		if value == nil || strings.TrimSpace(value.String()) == "" {
			return nil, "", fmt.Errorf("文件缓存需要配置 cache.fileDir")
		}
		return file.NewAdapterFile(value.String()), "file", nil
	case "memory":
		return gcache.NewAdapterMemory(), "memory", nil
	default:
		return nil, "", fmt.Errorf("不支持的缓存驱动 %q，可选 auto|redis|sql|file|memory", name)
	}
}

// hasRedisConfig 判断是否配置了可创建客户端的 Redis 地址，避免 auto 模式直接调用 g.Redis() 触发 panic。
func hasRedisConfig(ctx context.Context) bool {
	if configured, ok := gredis.GetConfig(); ok && configured.Address != "" {
		return true
	}
	value, err := g.Cfg().Get(ctx, "redis.default.address")
	if err == nil && value != nil && strings.TrimSpace(value.String()) != "" {
		return true
	}
	return false
}

// hasDatabaseConfig 判断是否配置了业务数据库，开发零依赖模式下避免调用 g.DB() 触发 panic。
func hasDatabaseConfig(ctx context.Context) bool {
	for _, key := range []string{"database.default.link", "database.default.type"} {
		value, err := g.Cfg().Get(ctx, key)
		if err == nil && value != nil && strings.TrimSpace(value.String()) != "" {
			return true
		}
	}
	return false
}

// newRedisAdapterSafe 创建 Redis 适配器，配置异常时返回 nil 而不是 panic。
func newRedisAdapterSafe() (adapter gcache.Adapter) {
	defer func() {
		if recover() != nil {
			adapter = nil
		}
	}()
	return gcache.NewAdapterRedis(g.Redis())
}

// pingRedis 验证 Redis 是否可用
func pingRedis(ctx context.Context) (err error) {
	if !hasRedisConfig(ctx) {
		return fmt.Errorf("redis.default.address 未配置")
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("创建 Redis 客户端失败: %v", r)
		}
	}()
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = g.Redis().Do(probeCtx, "PING")
	return err
}
