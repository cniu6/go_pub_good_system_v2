package token

import (
	"context"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/library/cache"
	"hotgo/internal/model"
)

// controlledCache uses a virtual cache clock and pauses exactly one renewal write.
// The production login, renewal and kick functions still run unchanged.
type controlledCache struct {
	gcache.Adapter
	mu          sync.Mutex
	now         time.Time
	expires     map[any]time.Time
	tokenKey    string
	sessionKey  string
	armed       atomic.Bool
	blocked     atomic.Bool
	entered     chan struct{}
	resume      chan struct{}
	finished    chan struct{}
	releaseOnce sync.Once
	finishOnce  sync.Once
}

func newControlledCache() *controlledCache {
	return &controlledCache{
		Adapter: gcache.NewAdapterMemory(), now: time.Now(), expires: make(map[any]time.Time),
		entered: make(chan struct{}), resume: make(chan struct{}), finished: make(chan struct{}),
	}
}

func (c *controlledCache) Set(ctx context.Context, key, value any, ttl time.Duration) error {
	if key == c.tokenKey && c.armed.CompareAndSwap(true, false) {
		c.blocked.Store(true)
		close(c.entered)
		select {
		case <-c.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	if ttl < 0 || value == nil {
		delete(c.expires, key)
		_, err := c.Adapter.Remove(ctx, key)
		c.mu.Unlock()
		return err
	}
	if ttl > 0 {
		c.expires[key] = c.now.Add(ttl)
	} else {
		delete(c.expires, key)
	}
	err := c.Adapter.Set(ctx, key, value, 0)
	c.mu.Unlock()
	if key == c.sessionKey && c.blocked.Load() {
		c.finishOnce.Do(func() { close(c.finished) })
	}
	return err
}

func (c *controlledCache) Get(ctx context.Context, key any) (*gvar.Var, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if expiry, ok := c.expires[key]; ok && !c.now.Before(expiry) {
		delete(c.expires, key)
		if _, err := c.Adapter.Remove(ctx, key); err != nil {
			return nil, err
		}
		return gvar.New(nil), nil
	}
	return c.Adapter.Get(ctx, key)
}

func (c *controlledCache) Contains(ctx context.Context, key any) (bool, error) {
	value, err := c.Get(ctx, key)
	return value != nil && !value.IsNil(), err
}

func (c *controlledCache) GetExpire(ctx context.Context, key any) (time.Duration, error) {
	if value, err := c.Get(ctx, key); err != nil || value.IsNil() {
		return -1, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if expiry, ok := c.expires[key]; ok {
		return expiry.Sub(c.now), nil
	}
	return 0, nil
}

func (c *controlledCache) Remove(ctx context.Context, keys ...any) (*gvar.Var, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, key := range keys {
		delete(c.expires, key)
	}
	return c.Adapter.Remove(ctx, keys...)
}

func (c *controlledCache) advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(duration)
}

func (c *controlledCache) release() { c.releaseOnce.Do(func() { close(c.resume) }) }

func testRequest(header string) *ghttp.Request {
	r := httptest.NewRequest("GET", "http://example.test/admin/member/info", nil)
	r.Header.Set("Authorization", "Bearer "+header)
	return &ghttp.Request{Request: r}
}

func setupControlledCache(t *testing.T) *controlledCache {
	t.Helper()
	cfg := g.Cfg()
	originalAdapter, originalTokenConfig := cfg.GetAdapter(), GetConfig()
	adapter, err := gcfg.NewAdapterContent("cache:\n  adapter: memory\nsystem:\n  isCluster: false\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(adapter)
	cache.SetAdapter(context.Background())
	store := newControlledCache()
	cache.Instance().SetAdapter(store)
	SetConfig(&model.TokenConfig{
		SecretKey: "local-test-signing-key", Expires: 3600, AutoRefresh: true,
		RefreshInterval: 1, MaxRefreshTimes: 30, MultiLogin: true,
	})
	t.Cleanup(func() {
		store.release()
		if store.blocked.Load() {
			select {
			case <-store.finished:
			case <-time.After(5 * time.Second):
				t.Error("renewal goroutine did not complete")
			}
		}
		SetConfig(originalTokenConfig)
		cfg.SetAdapter(originalAdapter)
		_ = store.Adapter.Close(context.Background())
	})
	return store
}

func waitFor(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal(message)
	}
}

func TestKickDuringRenewalCannotRestoreSession(t *testing.T) {
	for _, elapsed := range []time.Duration{0, 2 * time.Minute} {
		t.Run(elapsed.String(), func(t *testing.T) {
			ctx := context.Background()
			store := setupControlledCache(t)
			user := &model.Identity{Id: 7001, App: "admin"}
			header, _, err := Login(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			claims, err := parseToken(ctx, header)
			if err != nil {
				t.Fatal(err)
			}
			store.tokenKey = GetTokenKey(user.App, GetAuthKey(header))
			store.sessionKey = GetSessionKey(user.App, user.Id, claims.ID)

			raw, err := store.Get(ctx, store.tokenKey)
			if err != nil {
				t.Fatal(err)
			}
			var old Token
			if err = raw.Scan(&old); err != nil {
				t.Fatal(err)
			}
			// The old cache entry has one minute left; the pending renewal will extend it to an hour.
			old.ExpireAt = time.Now().Add(time.Minute).Unix()
			old.RefreshAt = time.Now().Add(-time.Hour).Unix()
			if err = store.Set(ctx, store.tokenKey, &old, time.Minute); err != nil {
				t.Fatal(err)
			}
			store.armed.Store(true)

			if _, err = ParseLoginUser(testRequest(header)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, store.entered, "renewal did not reach the controlled write")
			// This kick can run on a second instance: it does not use the renewal's local mutex.
			if err = KickSession(ctx, user.App, user.Id, claims.ID, ""); err != nil {
				t.Fatal(err)
			}
			if exists, err := store.Contains(ctx, store.tokenKey); err != nil || exists {
				t.Fatalf("kick did not delete token: exists=%v err=%v", exists, err)
			}
			store.release()
			waitFor(t, store.finished, "renewal did not finish after release")
			if exists, err := store.Contains(ctx, store.tokenKey); err != nil || !exists {
				t.Fatalf("test did not reproduce the late write: exists=%v err=%v", exists, err)
			}
			store.advance(elapsed)
			if _, err = ParseLoginUser(testRequest(header)); err == nil {
				t.Fatalf("kicked token was accepted after late renewal and %v", elapsed)
			}
		})
	}
}

func TestRevokedDeviceNotListedAfterLateRenewal(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	user := &model.Identity{Id: 7002, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := parseToken(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	key := GetTokenKey(user.App, GetAuthKey(header))
	raw, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var old Token
	if err = raw.Scan(&old); err != nil {
		t.Fatal(err)
	}
	if err = KickSession(ctx, user.App, user.Id, claims.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err = store.Set(ctx, key, &old, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = addSession(ctx, user.App, user.Id, &old, GetAuthKey(header), time.Hour); err != nil {
		t.Fatal(err)
	}
	list, err := ListSessions(ctx, user.App, user.Id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("revoked device still appears in session list: %d", len(list))
	}
}
