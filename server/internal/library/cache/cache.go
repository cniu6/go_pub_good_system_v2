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

// Instance 缓存实例
func Instance() *gcache.Cache {
	if cache == nil {
		panic("cache uninitialized.")
	}
	return cache
}

// SetAdapter 设置缓存适配器
func SetAdapter(ctx context.Context) {
	var (
		adapter gcache.Adapter
		mode    = g.Cfg().MustGet(ctx, "cache.adapter", "redis").String()
	)

	switch mode {
	case "redis":
		// 默认驱动，启动时直接验证连通性，避免服务起来后所有会话/限速请求才报错
		if err := pingRedis(ctx); err != nil {
			g.Log().Fatalf(ctx, "Redis 连接失败，缓存驱动为 redis。请检查 redis.default.address/pass 配置，或在无 Redis 时改用 cache.adapter=sql：%+v", err)
			return
		}
		adapter = gcache.NewAdapterRedis(g.Redis())
	case "pgsql", "sql":
		dbType := g.DB().GetConfig().Type
		if !sqlcache.IsSupported(dbType) {
			g.Log().Fatalf(ctx, "SQL 缓存不支持当前数据库类型[%v]，请使用 redis，或改用 mysql/postgresql", dbType)
			return
		}
		sqlAdapter := sqlcache.New(g.DB()).(*sqlcache.Adapter)
		if err := sqlAdapter.EnsureTable(ctx); err != nil {
			g.Log().Fatalf(ctx, "初始化 SQL 缓存表失败，请检查数据库权限：%+v", err)
			return
		}
		g.Log().Warning(ctx, "正在使用 SQL 数据库作为缓存驱动，性能远低于 Redis，仅建议在无 Redis 的过渡期使用")
		adapter = sqlAdapter
	case "file":
		fileDir := g.Cfg().MustGet(ctx, "cache.fileDir").String()
		if fileDir == "" {
			g.Log().Fatal(ctx, "file path must be configured for file caching.")
			return
		}

		if !gfile.Exists(fileDir) {
			if err := gfile.Mkdir(fileDir); err != nil {
				g.Log().Fatalf(ctx, "failed to create the cache directory. procedure, err:%+v", err)
				return
			}
		}
		adapter = file.NewAdapterFile(fileDir)
	case "memory":
		adapter = gcache.NewAdapterMemory()
	default:
		g.Log().Fatalf(ctx, "不支持的缓存驱动[%v]，可选：redis|pgsql|file|memory", mode)
		return
	}

	// 数据库缓存，默认和通用缓冲驱动一致，如果你不想使用默认的，可以自行调整
	g.DB().GetCache().SetAdapter(adapter)

	// 通用缓存
	cache = gcache.New()
	cache.SetAdapter(adapter)

	// 登录会话、限速、分布式锁都要求多个实例看到同一份状态，
	// 单机驱动在多实例部署时会各自为政，导致改密后旧令牌在别的实例继续有效。
	if isClusterDeployment(ctx) && (mode == "memory" || mode == "file") {
		g.Log().Fatalf(ctx,
			"检测到集群部署，但缓存驱动为[%v]。请将 cache.adapter 设为 redis（或在无 Redis 时使用 pgsql），否则登录会话、限速、锁无法跨实例共享。", mode)
		return
	}

	g.Log().Debugf(ctx, "cache adapter initialized: %v", mode)
}

// isClusterDeployment 判断是否以集群模式部署，与集群同步开关保持一致
func isClusterDeployment(ctx context.Context) bool {
	return simple.IsCluster(ctx)
}

// pingRedis 启动时验证 Redis 可用，避免带病启动
func pingRedis(ctx context.Context) error {
	_, err := g.Redis().Do(ctx, "PING")
	return err
}
