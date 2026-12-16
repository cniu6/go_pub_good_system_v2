package common

import (
	"context"
	"encoding/json"
	"fmt"
	_ "github.com/gogf/gf/contrib/nosql/redis/v2"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/library/cache"
)

func TestCheckSyncRedirectRejectsExternalNormalization(t *testing.T) {
	cases := []struct {
		name     string
		redirect string
		wantErr  bool
	}{
		{name: "relative path", redirect: "/admin/profile"},
		{name: "same origin", redirect: "https://example.com/admin/profile"},
		{name: "same origin case insensitive", redirect: "HTTPS://EXAMPLE.COM/admin/profile"},
		{name: "protocol relative", redirect: "//evil.example/phish", wantErr: true},
		{name: "backslash authority", redirect: `\\evil.example\phish`, wantErr: true},
		{name: "single backslash", redirect: `\evil.example`, wantErr: true},
		{name: "encoded backslash", redirect: "%5C%5Cevil.example%2Fphish", wantErr: true},
		{name: "encoded protocol relative", redirect: "%2F%2Fevil.example/phish", wantErr: true},
		{name: "javascript scheme", redirect: "javascript:alert(1)", wantErr: true},
		{name: "data scheme", redirect: "data:text/html,phish", wantErr: true},
		{name: "foreign host", redirect: "https://evil.example/phish", wantErr: true},
		{name: "foreign scheme", redirect: "http://example.com/phish", wantErr: true},
		{name: "userinfo", redirect: "https://user@example.com/phish", wantErr: true},
		{name: "leading whitespace", redirect: " /admin/profile", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSyncRedirect(tc.redirect, "https://example.com")
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkSyncRedirect(%q) err=%v, wantErr=%v", tc.redirect, err, tc.wantErr)
			}
		})
	}
}

func TestWechatAuthorizeStateIsAtomicAndSingleUse(t *testing.T) {
	for _, mode := range []string{"memory", "file"} {
		t.Run(mode, func(t *testing.T) {
			checkOneTimeState(t, fmt.Sprintf("cache:\n  adapter: %s\n  fileDir: '%s'\n", mode, t.TempDir()))
		})
	}
}

func TestWechatSharedRedisState(t *testing.T) {
	if os.Getenv("HOTGO_REDIS_INTEGRATION") != "1" {
		t.Skip("requires dedicated loopback Redis")
	}
	addr := os.Getenv("HOTGO_CACHE_REDIS_ADDR")
	host, _, err := net.SplitHostPort(addr)
	db, dbErr := strconv.Atoi(os.Getenv("HOTGO_CACHE_REDIS_DB"))
	if err != nil || !net.ParseIP(host).IsLoopback() || dbErr != nil || db < 10 {
		t.Fatal("requires loopback Redis DB >=10")
	}
	raw, err := json.Marshal(map[string]any{"cache": g.Map{"adapter": "redis"}, "redis": g.Map{"default": g.Map{"address": addr, "db": db, "pass": os.Getenv("HOTGO_CACHE_REDIS_PASS")}}})
	if err != nil {
		t.Fatal(err)
	}
	checkOneTimeState(t, string(raw))
}

func checkOneTimeState(t *testing.T, content string) {
	ctx := context.Background()
	cfg := g.Cfg()
	previousConfig := cfg.GetAdapter()
	adapter, err := gcfg.NewAdapterContent(content)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.SetAdapter(previousConfig) })
	cfg.SetAdapter(adapter)
	if err = cache.SetAdapter(ctx); err != nil {
		t.Fatal(err)
	}
	store := cache.Instance()
	t.Cleanup(func() { _ = store.Close(ctx) })

	service := NewCommonWechat()
	state := fmt.Sprintf("state-%d", time.Now().UnixNano())
	encoded, marshalErr := json.Marshal(&AuthorizeCallState{State: state, CacheKey: "openid-cache", Tick: gtime.Now()})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var roundTrip AuthorizeCallState
	if err = json.Unmarshal(encoded, &roundTrip); err != nil || roundTrip.CacheKey != "openid-cache" {
		t.Fatalf("authorize state cacheKey lost in serialization: %+v %v", roundTrip, err)
	}
	key := wechatAuthorizeStateKey(state)
	if err := store.Set(ctx, key, &AuthorizeCallState{State: state, CacheKey: "openid-cache", Tick: gtime.Now()}, time.Minute); err != nil {
		t.Fatal(err)
	}
	// 每个请求使用单独的服务对象，确保互斥逻辑不依赖本机服务锁。
	var wg sync.WaitGroup
	var winners int
	var winnersMu sync.Mutex
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, ok, err := NewCommonWechat().takeAuthorizeState(ctx, state)
			if err != nil {
				t.Errorf("take: %v", err)
			}
			if err == nil && ok && data != nil && data.CacheKey == "openid-cache" {
				winnersMu.Lock()
				winners++
				winnersMu.Unlock()
			}
		}()
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("authorization state winners = %d, want 1", winners)
	}
	if err := store.Set(ctx, key, &AuthorizeCallState{State: state, CacheKey: "test", Tick: gtime.Now().Add(-11 * time.Minute)}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := service.takeAuthorizeState(ctx, state); err != nil || ok {
		t.Fatalf("stale state accepted: ok=%v err=%v", ok, err)
	}
}

func TestTakeAuthorizeStateRejectsEmptyState(t *testing.T) {
	service := NewCommonWechat()
	if _, ok, err := service.takeAuthorizeState(context.Background(), ""); ok || err != nil {
		t.Fatal("empty authorization state unexpectedly matched")
	}
}
