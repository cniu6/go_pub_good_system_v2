package websocket

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache"
)

// batchCountingCache 统计 Get 调用次数，用于验证令牌校验走批量读取而非逐键读取。
type batchCountingCache struct {
	gcache.Adapter
	gets  atomic.Int32
	mgets atomic.Int32
}

func (c *batchCountingCache) Get(ctx context.Context, key any) (*gvar.Var, error) {
	c.gets.Add(1)
	return c.Adapter.Get(ctx, key)
}

// MGet 直接读取底层适配器，避免再经 cache.GetMany 回到自身形成递归。
func (c *batchCountingCache) MGet(ctx context.Context, keys ...string) (map[string]*gvar.Var, error) {
	c.mgets.Add(1)
	result := make(map[string]*gvar.Var, len(keys))
	for _, key := range keys {
		value, err := c.Adapter.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, nil
}

// TestTokenValidationUsesSingleBatchRead 每条校验只发起一次批量读取，而不是多次单键往返。
func TestTokenValidationUsesSingleBatchRead(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 93003)
	pair := newWSClientPair(t, header, user)
	original := cache.Instance().GetAdapter()
	counter := &batchCountingCache{Adapter: original}
	cache.Instance().SetAdapter(counter)
	t.Cleanup(func() { cache.Instance().SetAdapter(original) })
	// 读协程可能同时在做空闲校验，等它完成后再清零计数，避免并发读取导致计数不稳定。
	time.Sleep(1200 * time.Millisecond)
	counter.gets.Store(0)
	counter.mgets.Store(0)

	if !pair.client.tokenValid() {
		t.Fatal("valid token rejected")
	}
	if got := counter.mgets.Load(); got != 1 {
		t.Fatalf("expected one batch read, got mgets=%d gets=%d", got, counter.gets.Load())
	}
	if got := counter.gets.Load(); got != 0 {
		t.Fatalf("single-key reads must not be used: gets=%d", got)
	}
}
