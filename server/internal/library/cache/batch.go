package cache

import (
	"context"
	"fmt"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/os/gcache"
)

// RedisBatchAdapter 包装标准 Redis 缓存适配器，补充一次往返读取多个键的能力。
// 底层仍复用 gcache.AdapterRedis，所有既有行为保持不变。
type RedisBatchAdapter struct {
	*gcache.AdapterRedis
	client *gredis.Redis
}

func newRedisBatchAdapter(client *gredis.Redis) *RedisBatchAdapter {
	return &RedisBatchAdapter{AdapterRedis: gcache.NewAdapterRedis(client), client: client}
}

// MGet 单次 MGET 读取多个键；缺失键对应 nil 值，键顺序与返回值一一对应。
// GoFrame 的 MGet 在结果为空时直接返回 nil 映射且可能 panic，这里用底层命令自行映射并保持长度核对。
func (a *RedisBatchAdapter) MGet(ctx context.Context, keys ...string) (map[string]*gvar.Var, error) {
	result := make(map[string]*gvar.Var, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	args := make([]any, len(keys))
	for i, key := range keys {
		args[i] = key
	}
	value, err := a.client.Do(ctx, "MGET", args...)
	if err != nil {
		return nil, err
	}
	values := value.Vars()
	if len(values) != len(keys) {
		return nil, fmt.Errorf("redis MGET 返回数量 %d 与请求键数量 %d 不一致", len(values), len(keys))
	}
	for i, key := range keys {
		result[key] = values[i]
	}
	return result, nil
}

// IsRedisAdapter 判断适配器是否基于 Redis（含本包包装类型）。
func IsRedisAdapter(adapter gcache.Adapter) bool {
	switch adapter.(type) {
	case *gcache.AdapterRedis, *RedisBatchAdapter:
		return true
	default:
		return false
	}
}

// batchGetter 允许适配器实现单次批量读取，减少高频校验时的网络往返。
type batchGetter interface {
	MGet(ctx context.Context, keys ...string) (map[string]*gvar.Var, error)
}

// GetMany 批量读取缓存键：Redis 走单次 MGET；其他驱动逐个读取，任一错误立即返回。
// 调用方必须区分返回错误（基础设施故障）与值为 nil（键不存在）。
func GetMany(ctx context.Context, keys []string) (map[string]*gvar.Var, error) {
	result := make(map[string]*gvar.Var, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	adapter := Instance().GetAdapter()
	if getter, ok := adapter.(batchGetter); ok {
		return getter.MGet(ctx, keys...)
	}
	for _, key := range keys {
		value, err := adapter.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, nil
}
