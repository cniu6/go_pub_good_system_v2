package websocket

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache"
)

type failingReadCache struct {
	gcache.Adapter
	fail atomic.Bool
}

func (c *failingReadCache) Get(ctx context.Context, key any) (*gvar.Var, error) {
	if c.fail.Load() {
		return nil, errors.New("cache unavailable")
	}
	return c.Adapter.Get(ctx, key)
}

// TestTokenStatusDistinguishesCacheFailureFromRevocation 缓存不可用不能等同于令牌失效。
func TestTokenStatusDistinguishesCacheFailureFromRevocation(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 93001)
	pair := newWSClientPair(t, header, user)
	original := cache.Instance().GetAdapter()
	failing := &failingReadCache{Adapter: original}
	failing.fail.Store(true)
	cache.Instance().SetAdapter(failing)
	t.Cleanup(func() { cache.Instance().SetAdapter(original) })

	if got := pair.client.tokenStatus(); got != tokenUnavailable {
		t.Fatalf("cache failure status = %v, want tokenUnavailable", got)
	}
	failing.fail.Store(false)
	if got := pair.client.tokenStatus(); got != tokenValid {
		t.Fatalf("recovered cache status = %v, want tokenValid", got)
	}
}

// TestReadLoopDoesNotKickWhenCacheUnavailable 缓存抖动时连接保持，不发送终止 kick；
// 缓存恢复后消息继续被处理。
func TestReadLoopDoesNotKickWhenCacheUnavailable(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 93002)
	original := cache.Instance().GetAdapter()
	failing := &failingReadCache{Adapter: original}
	failing.fail.Store(true)
	cache.Instance().SetAdapter(failing)
	t.Cleanup(func() { cache.Instance().SetAdapter(original) })

	// 建连后立即进入缓存不可用窗口；read 循环应暂停处理而不是终止。
	pair := newWSClientPair(t, header, user)
	time.Sleep(1200 * time.Millisecond)
	if pair.client.isClosed() || pair.client.terminalKick.Load() {
		t.Fatal("cache outage must not kick a valid connection")
	}

	var handled atomic.Bool
	RegisterMsg(EventHandlers{"test/cache-recover": func(client *Client, req *WRequest) {
		handled.Store(true)
	}})
	t.Cleanup(func() { delete(routers, "test/cache-recover") })

	// 缓存恢复后，连接应继续可用并处理后续消息。
	failing.fail.Store(false)
	waitForCondition(t, 3*time.Second, func() bool { return pair.client.tokenStatus() == tokenValid })
	if err := pair.remote.WriteJSON(WRequest{Event: "test/cache-recover"}); err != nil {
		t.Fatalf("write after recovery: %v", err)
	}
	waitForCondition(t, 3*time.Second, handled.Load)
	if pair.client.isClosed() || pair.client.terminalKick.Load() {
		t.Fatal("recovered connection was closed")
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}
