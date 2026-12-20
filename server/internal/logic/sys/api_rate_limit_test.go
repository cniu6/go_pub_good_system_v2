package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/consts"
	"hotgo/internal/library/hgrds/ratelimit"
	"hotgo/internal/logic/middleware"
	"hotgo/internal/model"
	"hotgo/internal/service"
)

func TestApiRateLimitIdentityBucketInheritsFields(t *testing.T) {
	const memberID = int64(27)
	runtime := newApiRateLimitRuntime(&model.ApiRateLimitConfig{
		Defaults: map[string]model.ApiRateLimitApplication{
			consts.AppAdmin: {Identity: &model.ApiRateLimitBucket{Rate: 5, Burst: 10}},
		},
		Tiers: []model.ApiRateLimitTier{{Key: "custom", Name: "自定义", Rate: 3, Burst: 8}},
	})
	runtime.members[memberID] = "custom"
	key, err := apiRateLimitRuleKey(consts.AppAdmin, http.MethodGet, "/member/list")
	if err != nil {
		t.Fatal(err)
	}
	runtime.tierRules["custom\x00"+key] = model.ApiRateLimitTierRule{
		TierKey: "custom", App: consts.AppAdmin, Method: http.MethodGet, Path: "/member/list", Rate: 1,
	}

	_, bucket, tierKey, found := apiRateLimitIdentityBucket(runtime, &model.Identity{
		Id: memberID, App: consts.AppAdmin,
	}, http.MethodGet, "/member/list", func() bool { return false })
	if !found {
		t.Fatal("identity bucket was not found")
	}
	if tierKey != "custom" || bucket.Rate != 1 || bucket.Burst != 8 {
		t.Fatalf("bucket = tier:%q rate:%v burst:%d, want custom / 1 / 8", tierKey, bucket.Rate, bucket.Burst)
	}

	runtime.tierRules["custom\x00"+key] = model.ApiRateLimitTierRule{
		TierKey: "custom", App: consts.AppAdmin, Method: http.MethodGet, Path: "/member/list", Burst: 4,
	}
	_, bucket, _, found = apiRateLimitIdentityBucket(runtime, &model.Identity{
		Id: memberID, App: consts.AppAdmin,
	}, http.MethodGet, "/member/list", func() bool { return false })
	if !found || bucket.Rate != 3 || bucket.Burst != 4 {
		t.Fatalf("single burst override did not inherit tier rate: found:%v rate:%v burst:%d", found, bucket.Rate, bucket.Burst)
	}

	member := fmt.Sprint(memberID)
	listKey := apiRateLimitBucketKey(1, consts.AppAdmin, http.MethodGet, "/member/list", "", "member:custom", member)
	viewKey := apiRateLimitBucketKey(1, consts.AppAdmin, http.MethodGet, "/member/view", "", "member:custom", member)
	if listKey == viewKey {
		t.Fatal("different API paths must not share an administrator identity bucket")
	}
}

func TestApiRateLimitIdentityTierPriority(t *testing.T) {
	const roleID = int64(2)
	runtime := newApiRateLimitRuntime(&model.ApiRateLimitConfig{
		Defaults: map[string]model.ApiRateLimitApplication{
			consts.AppAdmin: {Identity: &model.ApiRateLimitBucket{Rate: 5, Burst: 10}},
		},
		Tiers: []model.ApiRateLimitTier{
			{Key: "individual", Rate: 12, Burst: 24},
			{Key: "super", Rate: 20, Burst: 40, SuperAdmin: true},
			{Key: "role", Rate: 8, Burst: 16},
		},
	})
	runtime.members[1] = "individual"
	runtime.roles[roleID] = "role"
	for _, test := range []struct {
		name      string
		memberID  int64
		roleID    int64
		isSuper   bool
		wantTier  string
		wantRate  float64
		wantBurst int64
	}{
		{name: "individual overrides super and role", memberID: 1, roleID: roleID, isSuper: true, wantTier: "individual", wantRate: 12, wantBurst: 24},
		{name: "super overrides role", memberID: 2, roleID: roleID, isSuper: true, wantTier: "super", wantRate: 20, wantBurst: 40},
		{name: "role overrides application", memberID: 3, roleID: roleID, wantTier: "role", wantRate: 8, wantBurst: 16},
		{name: "unassigned inherits application", memberID: 4, wantRate: 5, wantBurst: 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			user := &model.Identity{Id: test.memberID, RoleId: test.roleID, App: consts.AppAdmin}
			_, bucket, tier, found := apiRateLimitIdentityBucket(runtime, user, http.MethodGet, "/member/list", func() bool {
				return test.isSuper
			})
			if !found || tier != test.wantTier || bucket.Rate != test.wantRate || bucket.Burst != test.wantBurst {
				t.Fatalf("tier=%q bucket=%+v found=%t, want %q %v/%d", tier, bucket, found, test.wantTier, test.wantRate, test.wantBurst)
			}
		})
	}
}

func TestApiRateLimitSnapshotSeparatesYamlDefaultsAndDatabaseOverrides(t *testing.T) {
	config := &model.ApiRateLimitConfig{
		Defaults: map[string]model.ApiRateLimitApplication{
			consts.AppApi: {IP: &model.ApiRateLimitBucket{Rate: 10, Burst: 20}},
		},
		Tiers: []model.ApiRateLimitTier{{Key: "standard", Name: "标准", Rate: 5, Burst: 10}},
		Routes: []model.ApiRateLimitRouteConfig{{
			App: consts.AppApi, Method: http.MethodGet, Path: "/health",
			IP: model.ApiRateLimitBucket{Rate: 2, Burst: 4},
		}},
	}
	runtime := newApiRateLimitRuntime(config)
	ruleKey, err := apiRateLimitRuleKey(consts.AppApi, http.MethodGet, "/custom")
	if err != nil {
		t.Fatal(err)
	}
	runtime.databaseRules[ruleKey] = model.ApiRateLimitRule{
		App: consts.AppApi, Method: http.MethodGet, Path: "/custom", Enabled: true, IPRate: 1, IPBurst: 2,
	}
	tier := model.ApiRateLimitTier{Key: "custom", Name: "自定义", Rate: 3, Burst: 6}
	runtime.databaseTiers[tier.Key] = tier
	limiter := NewSysApiRateLimit()
	limiter.current.Store(runtime)

	snapshot, err := limiter.GetSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.DefaultRules) != 1 || snapshot.DefaultRules[0].Path != "/health" {
		t.Fatalf("YAML route defaults = %+v, want only /health", snapshot.DefaultRules)
	}
	if len(snapshot.Rules) != 1 || snapshot.Rules[0].Path != "/custom" {
		t.Fatalf("database route overrides = %+v, want only /custom", snapshot.Rules)
	}
	if len(snapshot.DefaultTiers) != 1 || snapshot.DefaultTiers[0].Key != "standard" {
		t.Fatalf("YAML tier defaults = %+v, want standard", snapshot.DefaultTiers)
	}
	if len(snapshot.Tiers) != 1 || snapshot.Tiers[0].Key != "custom" {
		t.Fatalf("database tiers = %+v, want custom", snapshot.Tiers)
	}
}

func TestApiRateLimitIPBucketDatabaseOverrideInheritsYamlRoute(t *testing.T) {
	runtime := newApiRateLimitRuntime(&model.ApiRateLimitConfig{
		Defaults: map[string]model.ApiRateLimitApplication{
			consts.AppApi: {IP: &model.ApiRateLimitBucket{Rate: 10, Burst: 20}},
		},
		Routes: []model.ApiRateLimitRouteConfig{{
			App: consts.AppApi, Method: http.MethodGet, Path: "/health",
			IP: model.ApiRateLimitBucket{Rate: 2, Burst: 4}, BucketGroup: "health-default",
		}},
	})
	key, err := apiRateLimitRuleKey(consts.AppApi, http.MethodGet, "/health")
	if err != nil {
		t.Fatal(err)
	}
	override := model.ApiRateLimitRule{App: consts.AppApi, Method: http.MethodGet, Path: "/health", Enabled: true}
	runtime.databaseRules[key] = override
	runtime.rules[key] = override

	rule, bucket, found := apiRateLimitIPBucket(runtime, consts.AppApi, http.MethodGet, "/health")
	if !found || bucket.Rate != 2 || bucket.Burst != 4 || rule.BucketGroup != "health-default" {
		t.Fatalf("effective route = %+v, bucket = %+v, found = %v; want YAML bucket 2/4 and shared group", rule, bucket, found)
	}
}

func TestApiRateLimitSnapshotEmptyTrustedProxiesIsArray(t *testing.T) {
	runtime := newApiRateLimitRuntime(&model.ApiRateLimitConfig{TrustedProxies: []string{}})
	limiter := NewSysApiRateLimit()
	limiter.current.Store(runtime)

	snapshot, err := limiter.GetSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(snapshot.TrustedProxies)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "[]" {
		t.Fatalf("empty trusted proxies encoded as %s, want []", encoded)
	}
}

func TestReadApiRateLimitConfigPreservesUpgradeDefaults(t *testing.T) {
	const legacy = "router:\n  admin:\n    loginRateLimit:\n      trustedProxies: [192.0.2.10]\n"
	for _, test := range []struct {
		name, extra string
		enabled     bool
		proxies     int
	}{
		{name: "legacy config", enabled: true, proxies: 1},
		{name: "partial config", extra: "rateLimit:\n  defaults:\n    api:\n      ip: {rate: 12, burst: 24}\n", enabled: true, proxies: 1},
		{name: "explicit settings", extra: "rateLimit:\n  enabled: false\n  trustedProxies: []\n", enabled: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter, err := gcfg.NewAdapterContent(legacy + test.extra)
			if err != nil {
				t.Fatal(err)
			}
			config, err := readApiRateLimitConfig(context.Background(), gcfg.NewWithAdapter(adapter))
			if err != nil {
				t.Fatal(err)
			}
			if config.Enabled != test.enabled || len(config.TrustedProxies) != test.proxies {
				t.Fatalf("enabled=%t, proxies=%v; want enabled=%t and %d proxies", config.Enabled, config.TrustedProxies, test.enabled, test.proxies)
			}
			if test.name == "partial config" && config.Defaults[consts.AppApi].IP.Rate != 12 {
				t.Fatal("explicit API quota must replace the built-in default")
			}
			runtime := newApiRateLimitRuntime(config)
			for _, path := range []string{"/site/accountLogin", "/site/mobileLogin"} {
				rule, bucket, found := apiRateLimitIPBucket(runtime, consts.AppAdmin, http.MethodPost, path)
				if !found || rule.BucketGroup != "admin-login" || bucket.Burst != 10 || bucket.Rate != 1.0/6 {
					t.Fatalf("missing upgrade login protection: rule=%+v bucket=%+v found=%v", rule, bucket, found)
				}
			}
		})
	}
}

func TestApiRateLimitSettingsOverrideAndRestore(t *testing.T) {
	config := &model.ApiRateLimitConfig{Enabled: true, TrustedProxies: []string{"192.0.2.10"}}
	disabled := false
	noProxies := []string{}
	limiter := NewSysApiRateLimit()
	runtime := newApiRateLimitRuntime(config)
	if err := runtime.applyOverrides(&model.ApiRateLimitOverrides{Settings: model.ApiRateLimitSettings{
		Enabled: &disabled, TrustedProxies: &noProxies,
	}}); err != nil {
		t.Fatal(err)
	}
	limiter.current.Store(runtime)
	snapshot, err := limiter.GetSnapshot(context.Background())
	if err != nil || snapshot.Enabled || !snapshot.DefaultEnabled || len(snapshot.TrustedProxies) != 0 || len(snapshot.DefaultTrustedProxies) != 1 {
		t.Fatalf("expected explicit disabled and empty proxy overrides over YAML defaults, got %+v (%v)", snapshot, err)
	}
	if snapshot.Settings.Enabled == nil || snapshot.Settings.TrustedProxies == nil {
		t.Fatalf("explicit overrides must not read back as inherited: %+v", snapshot.Settings)
	}
	*snapshot.Settings.Enabled = true
	if runtime.enabled() {
		t.Fatal("editing the response must not change the active policy")
	}

	limiter.current.Store(newApiRateLimitRuntime(config))
	snapshot, err = limiter.GetSnapshot(context.Background())
	if err != nil || !snapshot.Enabled || len(snapshot.TrustedProxies) != 1 || snapshot.Settings.Enabled != nil || snapshot.Settings.TrustedProxies != nil {
		t.Fatalf("removing overrides must restore YAML defaults, got %+v (%v)", snapshot, err)
	}
}

func TestApiRateLimitTierScansDatabaseKey(t *testing.T) {
	record := gdb.Record{"tier_key": gvar.New("priority"), "super_admin": gvar.New(true)}
	var tier model.ApiRateLimitTier
	if err := record.Struct(&tier); err != nil {
		t.Fatal(err)
	}
	if tier.Key != "priority" || !tier.SuperAdmin {
		t.Fatalf("database tier was not mapped: %+v", tier)
	}
}

func TestApiRateLimitSharedIPBucketRequiresMatchingQuota(t *testing.T) {
	config := &model.ApiRateLimitConfig{
		Routes: []model.ApiRateLimitRouteConfig{
			{App: consts.AppAdmin, Method: http.MethodPost, Path: "/site/accountLogin", BucketGroup: "login", IP: model.ApiRateLimitBucket{Rate: 1, Burst: 10}},
			{App: consts.AppAdmin, Method: http.MethodPost, Path: "/site/mobileLogin", BucketGroup: "login", IP: model.ApiRateLimitBucket{Rate: 1, Burst: 10}},
		},
	}
	override := model.ApiRateLimitRule{App: consts.AppAdmin, Method: http.MethodPost, Path: "/site/mobileLogin", Enabled: true, IPRate: 2, IPBurst: 10}
	if err := newApiRateLimitRuntime(config).applyOverrides(&model.ApiRateLimitOverrides{Rules: []model.ApiRateLimitRule{override}}); err == nil {
		t.Fatal("routes sharing one IP bucket must not set different rates")
	}
	override.BucketGroup = "mobile-login"
	if err := newApiRateLimitRuntime(config).applyOverrides(&model.ApiRateLimitOverrides{Rules: []model.ApiRateLimitRule{override}}); err != nil {
		t.Fatalf("separate IP buckets may use different rates: %v", err)
	}
}

func TestApiRateLimitReloadOnlyAdvancesRevision(t *testing.T) {
	ctx := context.Background()
	limiter := NewSysApiRateLimit()
	previous := newApiRateLimitRuntime(&model.ApiRateLimitConfig{})
	previous.revision = 8
	previous.stats[consts.AppApi].allowed.Add(3)
	limiter.current.Store(previous)

	next := newApiRateLimitRuntime(&model.ApiRateLimitConfig{})
	next.revision = 9
	loads := 0
	load := func(context.Context) (*apiRateLimitRuntime, error) {
		loads++
		return next, nil
	}
	if err := limiter.reload(ctx, 7, load); err != nil || loads != 0 {
		t.Fatalf("old notification must not reload the database: loads=%d err=%v", loads, err)
	}
	if err := limiter.reload(ctx, 10, load); err == nil || limiter.snapshot() != previous {
		t.Fatalf("database snapshot behind notification must not be installed: err=%v", err)
	}
	next.revision = 10
	if err := limiter.reload(ctx, 10, load); err != nil || limiter.snapshot() != next {
		t.Fatalf("latest database snapshot must be installed: err=%v", err)
	}
	if allowed := next.stats[consts.AppApi].allowed.Load(); allowed != 3 {
		t.Fatalf("reloading must retain process counters: allowed=%d", allowed)
	}
}

func TestValidateApiRateLimitOverrides(t *testing.T) {
	valid := model.ApiRateLimitOverrides{
		Revision: 1,
		Tiers:    []model.ApiRateLimitTier{{Key: "standard", Name: "标准", Rate: 5, Burst: 10}},
		TierRules: []model.ApiRateLimitTierRule{{
			TierKey: "standard", App: consts.AppAdmin, Method: http.MethodGet, Path: "/member/list", Rate: 1,
		}},
	}
	if err := validateApiRateLimitOverrides(&valid, nil); err != nil {
		t.Fatalf("single-field tier override should inherit remaining field: %v", err)
	}

	defaultTierBinding := model.ApiRateLimitOverrides{
		Revision:     1,
		RoleBindings: []model.ApiRateLimitRoleBinding{{RoleID: 2, TierKey: "yaml"}},
	}
	yamlTiers := map[string]model.ApiRateLimitTier{"yaml": {Key: "yaml", Name: "YAML 档位", Rate: 5, Burst: 10}}
	if err := validateApiRateLimitOverrides(&defaultTierBinding, yamlTiers); err != nil {
		t.Fatalf("bindings should be allowed to target YAML default tiers: %v", err)
	}

	emptyOverride := valid
	emptyOverride.TierRules = nil
	if err := validateApiRateLimitOverrides(&emptyOverride, nil); err != nil {
		t.Fatalf("removing a tier override should restore the tier default: %v", err)
	}

	duplicate := model.ApiRateLimitOverrides{
		Revision: 1,
		Rules: []model.ApiRateLimitRule{
			{App: consts.AppAdmin, Method: "post", Path: "/site/test/", IPRate: 1, IPBurst: 1},
			{App: consts.AppAdmin, Method: "POST", Path: "/site/test", IPRate: 1, IPBurst: 1},
		},
	}
	if err := validateApiRateLimitOverrides(&duplicate, nil); err == nil {
		t.Fatal("normalized duplicate routes must be rejected")
	}
}

func TestRequestIPHTTPResponsesAndHandlerGuard(t *testing.T) {
	prefix := "/api"
	for _, test := range []struct {
		name           string
		result         ratelimit.Result
		allowErr       error
		wantStatus     int
		wantRetryAfter string
	}{
		{name: "limited", result: ratelimit.Result{RetryAfterMS: 1501}, wantStatus: http.StatusTooManyRequests, wantRetryAfter: "2"},
		{name: "storage unavailable", allowErr: errors.New("test redis failure"), wantStatus: http.StatusServiceUnavailable, wantRetryAfter: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := newApiRateLimitRuntime(&model.ApiRateLimitConfig{
				Enabled: true,
				Defaults: map[string]model.ApiRateLimitApplication{
					consts.AppApi: {IP: &model.ApiRateLimitBucket{Rate: 1, Burst: 1}},
				},
			})
			limiter := NewSysApiRateLimit()
			limiter.current.Store(runtime)
			bucketKeys := make(chan string, 2)
			limiter.allowBucket = func(_ context.Context, key string, _ float64, _ int64) (ratelimit.Result, error) {
				bucketKeys <- key
				return test.result, test.allowErr
			}
			service.RegisterSysApiRateLimit(limiter)

			var handlerCalls atomic.Int32
			server := g.Server(fmt.Sprintf("api-rate-limit-test-%d", time.Now().UnixNano()))
			server.SetPort(0)
			server.SetDumpRouterMap(false)
			server.Group(prefix, func(group *ghttp.RouterGroup) {
				group.Middleware(middleware.NewMiddleware().ApiRateLimitIP)
				group.GET("/limited/{id}", func(r *ghttp.Request) {
					handlerCalls.Add(1)
					r.Response.Write("handler reached")
				})
			})
			server.Start()
			defer func() {
				server.Shutdown()
				service.RegisterSysApiRateLimit(NewSysApiRateLimit())
			}()

			request, err := http.NewRequest(http.MethodGet,
				fmt.Sprintf("http://127.0.0.1:%d%s/limited/one", server.GetListenedPort(), prefix), nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if response.StatusCode != test.wantStatus {
				t.Fatalf("status=%d, want %d; body=%s", response.StatusCode, test.wantStatus, body)
			}
			if got := response.Header.Get("Retry-After"); got != test.wantRetryAfter {
				t.Fatalf("Retry-After=%q, want %q", got, test.wantRetryAfter)
			}
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("response is not JSON: %v; body=%s", err, body)
			}
			for _, field := range []string{"code", "message", "timestamp", "traceID"} {
				if _, ok := payload[field]; !ok {
					t.Fatalf("standard response field %q missing from %s", field, body)
				}
			}
			request.URL.Path = prefix + "/limited/two"
			response, err = (&http.Client{Timeout: 5 * time.Second}).Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != test.wantStatus || len(bucketKeys) != 2 {
				t.Fatalf("second request did not use the limiter: status=%d attempts=%d", response.StatusCode, len(bucketKeys))
			}
			if first, second := <-bucketKeys, <-bucketKeys; first != second {
				t.Fatal("different path parameter values for the same route must share a bucket")
			}
			if got := handlerCalls.Load(); got != 0 {
				t.Fatalf("business handler called %d times on rejected request", got)
			}
		})
	}
}

func TestApiRateLimitDefaultLoginRoutesMergedWithExplicitRoutes(t *testing.T) {
	// 追加任意自定义路由时，缺失的默认登录接口保护仍要注入。
	explicitOnlyOther := &model.ApiRateLimitConfig{Routes: []model.ApiRateLimitRouteConfig{{
		App: consts.AppApi, Method: http.MethodGet, Path: "/health",
		IP: model.ApiRateLimitBucket{Rate: 2, Burst: 4},
	}}}
	applyApiRateLimitDefaults(explicitOnlyOther)
	runtime := newApiRateLimitRuntime(explicitOnlyOther)
	for _, path := range []string{"/site/accountLogin", "/site/mobileLogin"} {
		rule, bucket, found := apiRateLimitIPBucket(runtime, consts.AppAdmin, http.MethodPost, path)
		if !found || rule.BucketGroup != "admin-login" || bucket.Rate != 1.0/6 || bucket.Burst != 10 {
			t.Fatalf("missing default login rule %s: rule=%+v bucket=%+v found=%v", path, rule, bucket, found)
		}
	}
	if _, bucket, found := apiRateLimitIPBucket(runtime, consts.AppApi, http.MethodGet, "/health"); !found || bucket.Rate != 2 || bucket.Burst != 4 {
		t.Fatalf("explicit health rule changed: bucket=%+v found=%v", bucket, found)
	}

	// 显式自定义登录规则按用户值保留，不再被默认规则覆盖。
	disabled := false
	explicitLogin := &model.ApiRateLimitConfig{Routes: []model.ApiRateLimitRouteConfig{
		{App: consts.AppAdmin, Method: http.MethodPost, Path: "/site/accountLogin", BucketGroup: "custom-login", IP: model.ApiRateLimitBucket{Rate: 1, Burst: 3}},
		{App: consts.AppAdmin, Method: http.MethodPost, Path: "/site/mobileLogin", Enabled: &disabled, BucketGroup: "admin-login", IP: model.ApiRateLimitBucket{Rate: 1.0 / 6, Burst: 10}},
	}}
	applyApiRateLimitDefaults(explicitLogin)
	runtime = newApiRateLimitRuntime(explicitLogin)
	rule, bucket, found := apiRateLimitIPBucket(runtime, consts.AppAdmin, http.MethodPost, "/site/accountLogin")
	if !found || rule.BucketGroup != "custom-login" || bucket.Rate != 1 || bucket.Burst != 3 {
		t.Fatalf("explicit login rule overwritten: rule=%+v bucket=%+v found=%v", rule, bucket, found)
	}
	if _, _, found := apiRateLimitIPBucket(runtime, consts.AppAdmin, http.MethodPost, "/site/mobileLogin"); found {
		t.Fatal("explicit disabled login rule was re-enabled by defaults")
	}
	if len(explicitLogin.Routes) != 2 {
		t.Fatalf("routes appended for explicitly configured keys: %+v", explicitLogin.Routes)
	}
}
