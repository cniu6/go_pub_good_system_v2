// Package cache
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package cache

import (
	"context"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/os/gfile"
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

// SetAdapter 设置缓存适配器。
// adapter 支持 auto|redis|sql|file|memory：
//   - auto（默认）：优先 Redis，连不上时自动降级为进程内内存缓存，开发环境无需任何外部依赖
//   - redis：强制 Redis，连不上直接拒绝启动，生产环境推荐
//   - sql：使用业务库（MySQL/PostgreSQL），无 Redis 时的过渡方案
//   - file/memory：仅本机单进程调试
func SetAdapter(ctx context.Context) {
	adapter, resolved := resolveAdapter(ctx)

	g.DB().GetCache().SetAdapter(adapter)

	cache = gcache.New()
	cache.SetAdapter(adapter)
	mode = resolved

	// 登录会话、限速、分布式锁都要求多个实例看到同一份状态，
	// 单机驱动在多实例部署时会各自为政，导致改密后旧令牌在别的实例继续有效。
	if simple.IsCluster(ctx) && !IsShared() {
		g.Log().Fatalf(ctx,
			"检测到集群部署，但缓存驱动为[%v]。请将 cache.adapter 设为 redis（无 Redis 时用 sql），否则登录会话、限速、锁无法跨实例共享。", resolved)
		return
	}

	g.Log().Debugf(ctx, "cache adapter initialized: %v", resolved)
}

// resolveAdapter 解析并创建缓存适配器
func resolveAdapter(ctx context.Context) (gcache.Adapter, string) {
	name := g.Cfg().MustGet(ctx, "cache.adapter", "auto").String()
	switch name {
	case "auto", "":
		if err := pingRedis(ctx); err == nil {
			return gcache.NewAdapterRedis(g.Redis()), "redis"
		}
		g.Log().Warning(ctx,
			"未检测到可用的 Redis，已自动使用进程内内存缓存。该模式仅适合开发/单机调试；生产或集群请配置 cache.adapter=redis（无 Redis 时用 sql）。")
		return gcache.NewAdapterMemory(), "memory"
	case "redis":
		if err := pingRedis(ctx); err != nil {
			g.Log().Fatalf(ctx, "Redis 连接失败，缓存驱动为 redis。请检查 redis.default.address/pass，或把 cache.adapter 改为 auto 让开发环境自动降级：%+v", err)
			return nil, "redis"
		}
		return gcache.NewAdapterRedis(g.Redis()), "redis"
	case "pgsql", "sql":
		dbType := g.DB().GetConfig().Type
		if !sqlcache.IsSupported(dbType) {
			g.Log().Fatalf(ctx, "SQL 缓存不支持当前数据库类型[%v]，请使用 redis 或 mysql/postgresql", dbType)
			return nil, "sql"
		}
		sqlAdapter, ok := sqlcache.New(g.DB()).(*sqlcache.Adapter)
		if !ok {
			g.Log().Fatalf(ctx, "SQL 缓存初始化失败")
			return nil, "sql"
		}
		if err := sqlAdapter.EnsureTable(ctx); err != nil {
			g.Log().Fatalf(ctx, "初始化 SQL 缓存表失败，请检查数据库权限：%+v", err)
			return nil, "sql"
		}
		g.Log().Warning(ctx, "正在使用 SQL 数据库作为缓存驱动，性能远低于 Redis，仅建议在无 Redis 的过渡期使用")
		return sqlAdapter, "sql"
	case "file":
		fileDir := g.Cfg().MustGet(ctx, "cache.fileDir").String()
		if fileDir == "" {
			g.Log().Fatal(ctx, "file path must be configured for file caching.")
			return nil, "file"
		}
		if !gfile.Exists(fileDir) {
			if err := gfile.Mkdir(fileDir); err != nil {
				g.Log().Fatalf(ctx, "failed to create the cache directory. procedure, err:%+v", err)
				return nil, "file"
			}
		}
		return file.NewAdapterFile(fileDir), "file"
	case "memory":
		return gcache.NewAdapterMemory(), "memory"
	default:
		g.Log().Fatalf(ctx, "不支持的缓存驱动[%v]，可选：auto|redis|sql|file|memory", name)
		return nil, name
	}
}

// pingRedis 验证 Redis 是否可用
func pingRedis(ctx context.Context) error {
	_, err := g.Redis().Do(ctx, "PING")
	return err
}
