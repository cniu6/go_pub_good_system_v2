package token

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/library/cache"
	"hotgo/internal/model"
)

// TestSharedEpochRevocationAcrossInstances 验证共享缓存下换代撤销跨实例一致：
// 新世代发布后旧令牌立即失效，旧任务不能覆盖新世代。
// 默认跳过；设置 HOTGO_TOKEN_INTEGRATION=1、HOTGO_CACHE_REDIS_ADDR（loopback）、
// HOTGO_CACHE_REDIS_DB（>=10 的专用库）后运行。
func TestSharedEpochRevocationAcrossInstances(t *testing.T) {
	if os.Getenv("HOTGO_TOKEN_INTEGRATION") != "1" {
		t.Skip("set HOTGO_TOKEN_INTEGRATION=1 with a dedicated loopback Redis DB")
	}
	address := os.Getenv("HOTGO_CACHE_REDIS_ADDR")
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("HOTGO_CACHE_REDIS_ADDR must be an explicit loopback address")
	}
	db, err := strconv.Atoi(os.Getenv("HOTGO_CACHE_REDIS_DB"))
	if err != nil || db < 10 {
		t.Fatal("HOTGO_CACHE_REDIS_DB must be a dedicated DB numbered 10 or higher")
	}
	redis, err := gredis.New(&gredis.Config{Address: address, Db: db, Pass: os.Getenv("HOTGO_CACHE_REDIS_PASS")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = redis.Close(context.Background()) })
	ctx := context.Background()
	if _, err = redis.Do(ctx, "PING"); err != nil {
		t.Fatalf("redis ping failed: %v", err)
	}

	cfg := g.Cfg()
	oldCfg := cfg.GetAdapter()
	oldCache := cache.Instance()
	oldToken := GetConfig()
	content, err := gcfg.NewAdapterContent("cache:\n  adapter: redis\nsystem:\n  isCluster: false\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(content)
	cache.Instance().SetAdapter(gcache.NewAdapterRedis(redis))
	SetConfig(&model.TokenConfig{
		SecretKey: "integration-signing-key", Expires: 3600, AutoRefresh: false,
		MultiLogin: true,
	})
	t.Cleanup(func() {
		SetConfig(oldToken)
		cache.Instance().SetAdapter(oldCache.GetAdapter())
		cfg.SetAdapter(oldCfg)
	})

	user := &model.Identity{Id: 97001, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := cache.KeysByPrefix(ctx, cache.Instance().GetAdapter(), cache.Mode(), GetSessionPrefix(user.App, user.Id))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		t.Cleanup(func() { _, _ = cache.Instance().Remove(ctx, key) })
	}
	t.Cleanup(func() {
		_, _ = cache.Instance().Remove(ctx, GetEpochKey(user.App, user.Id))
		_, _ = cache.Instance().Remove(ctx, GetGlobalEpochKey(user.App), GetGlobalEpochGuardKey(user.App))
		_, _ = cache.Instance().Remove(ctx, GetRevokedKey(user.App, GetAuthKey(header)))
		_, _ = cache.Instance().Remove(ctx, GetTokenKey(user.App, GetAuthKey(header)))
	})

	if _, err = PeekLoginUser(testRequest(header)); err != nil {
		t.Fatalf("new token should be valid: %v", err)
	}
	epoch, err := newPolicyEpochForTest()
	if err != nil {
		t.Fatal(err)
	}
	if err = ApplyGlobalEpoch(ctx, user.App, epoch); err != nil {
		t.Fatal(err)
	}
	if _, err = PeekLoginUser(testRequest(header)); err == nil {
		t.Fatal("token survived shared epoch revocation")
	}
	if err = ApplyGlobalEpoch(ctx, user.App, "stale-"+strings.Repeat("0", 8)); err == nil {
		t.Fatal("stale task overwrote shared epoch")
	}
	if _, err = PeekLoginUser(testRequest(header)); err == nil {
		t.Fatal("stale task revived revoked token")
	}
}
