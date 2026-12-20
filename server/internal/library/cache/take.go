package cache

import (
	"context"
	"fmt"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
)

// Take 取出并删除一次性数据。Redis 和 SQL 的普通 Remove 会分开读、删，不能用于一次性授权。
func Take(ctx context.Context, key string) (*gvar.Var, error) {
	switch adapter := Instance().GetAdapter().(type) {
	case *gcache.AdapterRedis:
		const takeScript = `local value = redis.call('GET', KEYS[1])
if value then redis.call('DEL', KEYS[1]) end
return value`
		return g.Redis().GroupScript().Eval(ctx, takeScript, 1, []string{key}, nil)
	case *RedisBatchAdapter:
		const takeScript = `local value = redis.call('GET', KEYS[1])
if value then redis.call('DEL', KEYS[1]) end
return value`
		return adapter.client.GroupScript().Eval(ctx, takeScript, 1, []string{key}, nil)
	case *sqlcache.Adapter:
		return adapter.Take(ctx, key)
	case *gcache.AdapterMemory, *file.AdapterFile:
		// 单机驱动的 Remove 持锁取值并删除。内存驱动可能短暂保留过期项。
		if exists, err := adapter.Contains(ctx, key); err != nil || !exists {
			return nil, err
		}
		return adapter.Remove(ctx, key)
	default:
		return nil, fmt.Errorf("当前缓存驱动不支持一次性读取")
	}
}
