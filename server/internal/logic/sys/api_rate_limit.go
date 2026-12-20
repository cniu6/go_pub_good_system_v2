package sys

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
	"github.com/gogf/gf/v2/os/gcron"
	"hotgo/internal/consts"
	"hotgo/internal/global"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/hgrds/ratelimit"
	"hotgo/internal/model"
	"hotgo/internal/service"
	"hotgo/utility/simple"
)

const (
	apiRateLimitRevisionTable  = "hg_sys_api_rate_limit_revision"
	apiRateLimitSettingsTable  = "hg_sys_api_rate_limit_settings"
	apiRateLimitRulesTable     = "hg_sys_api_rate_limit_rule"
	apiRateLimitTiersTable     = "hg_sys_api_rate_limit_tier"
	apiRateLimitTierRulesTable = "hg_sys_api_rate_limit_tier_rule"
	apiRateLimitRolesTable     = "hg_sys_api_rate_limit_role_binding"
	apiRateLimitMembersTable   = "hg_sys_api_rate_limit_member_binding"
	apiRateLimitMaxRate        = 1_000_000.0
	apiRateLimitMaxBurst       = int64(1_000_000_000)
)

type apiRateLimitCounters struct {
	allowed     atomic.Uint64
	limited     atomic.Uint64
	unavailable atomic.Uint64
}

type apiRateLimitRuntime struct {
	config        *model.ApiRateLimitConfig
	settings      model.ApiRateLimitSettings
	defaults      map[string]model.ApiRateLimitApplication
	rules         map[string]model.ApiRateLimitRule
	yamlRules     map[string]model.ApiRateLimitRule
	databaseRules map[string]model.ApiRateLimitRule
	tiers         map[string]model.ApiRateLimitTier
	yamlTiers     map[string]model.ApiRateLimitTier
	databaseTiers map[string]model.ApiRateLimitTier
	tierRules     map[string]model.ApiRateLimitTierRule
	roles         map[int64]string
	members       map[int64]string
	stats         map[string]*apiRateLimitCounters
	revision      uint64
}

type sSysApiRateLimit struct {
	mu          sync.Mutex
	current     atomic.Pointer[apiRateLimitRuntime]
	allowBucket func(context.Context, string, float64, int64) (ratelimit.Result, error)
}

func init() {
	service.RegisterSysApiRateLimit(NewSysApiRateLimit())
}

func NewSysApiRateLimit() *sSysApiRateLimit {
	// 具体走 Redis 还是进程内限速，在 Init 时根据实际生效的缓存驱动决定
	return &sSysApiRateLimit{allowBucket: ratelimit.Allow}
}

// Init 读取 YAML 默认策略和数据库覆盖，构建首个不可变快照。
func (s *sSysApiRateLimit) Init(ctx context.Context) error {
	// 缓存不是 redis/sql 时说明没有可用的共享存储，限速改为进程内实现，
	// 否则每个请求都会因为连不上 Redis 返回 503，开发环境直接不可用。
	s.mu.Lock()
	if cache.Mode() == "redis" {
		s.allowBucket = ratelimit.Allow
	} else {
		limiter := ratelimit.NewMemory()
		s.allowBucket = limiter.Allow
		g.Log().Warning(ctx, "缓存驱动非共享模式，接口限速改为进程内实现，仅对当前实例生效")
		const job = "api-rate-limit-memory-cleanup"
		if _, err := gcron.AddSingleton(ctx, "*/10 * * * *", func(_ context.Context) {
			limiter.Cleanup(30 * time.Minute)
		}, job); err != nil {
			g.Log().Warningf(ctx, "注册内存限速清理任务失败 err:%+v", err)
		}
	}
	s.mu.Unlock()

	runtime, err := loadApiRateLimitRuntime(ctx)
	if err != nil {
		return err
	}
	s.storeRuntime(runtime)
	if simple.IsCluster(ctx) {
		// Pub/Sub 通知可能因断线或订阅尚未就绪而丢失，集群用单行版本校准补齐。
		const job = "api-rate-limit-reconcile"
		if _, err := gcron.AddSingleton(ctx, "*/30 * * * * *", s.reconcileRevision, job); err != nil {
			return gerror.Wrap(err, "注册 API 限速版本校准失败")
		}
		simple.Event().Register(consts.EventServerClose, func(_ context.Context, _ ...interface{}) {
			gcron.Remove(job)
		})
	}
	return nil
}

func readApiRateLimitConfig(ctx context.Context, cfg *gcfg.Config) (*model.ApiRateLimitConfig, error) {
	config := &model.ApiRateLimitConfig{Enabled: true}
	value, err := cfg.Get(ctx, "rateLimit")
	if err != nil {
		return nil, gerror.Wrap(err, "读取 API 限速配置失败")
	}
	if value != nil && !value.IsNil() {
		if err := value.Scan(config); err != nil {
			return nil, gerror.Wrap(err, "解析 API 限速配置失败")
		}
	}
	if config.TrustedProxies == nil {
		legacy, err := cfg.Get(ctx, "router.admin.loginRateLimit.trustedProxies", []string{})
		if err != nil {
			return nil, gerror.Wrap(err, "读取旧版可信代理配置失败")
		}
		config.TrustedProxies = legacy.Strings()
	}
	applyApiRateLimitDefaults(config)
	return config, nil
}

func loadApiRateLimitRuntime(ctx context.Context) (*apiRateLimitRuntime, error) {
	config, err := readApiRateLimitConfig(ctx, g.Cfg())
	if err != nil {
		return nil, err
	}
	runtime := newApiRateLimitRuntime(config)
	db := g.DB()
	opts := gdb.DefaultTxOptions()
	opts.ReadOnly = true
	// 版本行与覆盖表必须来自同一个读快照，不能把新策略挂在旧 Redis 桶版本上。
	if db.GetConfig().Type != "sqlite" {
		opts.Isolation = sql.LevelRepeatableRead
	}
	if err := db.TransactionWithOptions(ctx, opts, func(_ context.Context, tx gdb.TX) error {
		return loadApiRateLimitOverrides(tx, runtime)
	}); err != nil {
		return nil, err
	}
	return runtime, nil
}

// 旧版配置没有 rateLimit 段；默认保护不能因为升级配置文件而丢失。
func applyApiRateLimitDefaults(config *model.ApiRateLimitConfig) {
	if config.Defaults == nil {
		config.Defaults = make(map[string]model.ApiRateLimitApplication, 2)
	}
	admin := config.Defaults[consts.AppAdmin]
	if admin.IP == nil {
		admin.IP = &model.ApiRateLimitBucket{Rate: 20, Burst: 40}
	}
	if admin.Identity == nil {
		admin.Identity = &model.ApiRateLimitBucket{Rate: 5, Burst: 10}
	}
	if admin.SuperAdmin == nil {
		admin.SuperAdmin = &model.ApiRateLimitBucket{Rate: 20, Burst: 40}
	}
	config.Defaults[consts.AppAdmin] = admin
	api := config.Defaults[consts.AppApi]
	if api.IP == nil {
		api.IP = &model.ApiRateLimitBucket{Rate: 10, Burst: 20}
	}
	config.Defaults[consts.AppApi] = api
	if config.Tiers == nil {
		config.Tiers = []model.ApiRateLimitTier{
			{Key: "standard", Name: "普通管理员", Rate: admin.Identity.Rate, Burst: admin.Identity.Burst},
			{Key: "super", Name: "超管", Rate: admin.SuperAdmin.Rate, Burst: admin.SuperAdmin.Burst, SuperAdmin: true},
		}
	}
	// 默认登录保护按路由键合并：只补入配置中缺失的默认登录规则，
	// 已显式配置（包括 enabled:false 关闭或自定义额度）的同键规则保持不变。
	configured := make(map[string]struct{}, len(config.Routes))
	for _, rule := range config.Routes {
		key, err := apiRateLimitRuleKey(rule.App, rule.Method, rule.Path)
		if err != nil {
			continue
		}
		configured[key] = struct{}{}
	}
	for _, path := range []string{"/site/accountLogin", "/site/mobileLogin"} {
		key, err := apiRateLimitRuleKey(consts.AppAdmin, "POST", path)
		if err != nil {
			continue
		}
		if _, exists := configured[key]; exists {
			continue
		}
		config.Routes = append(config.Routes, model.ApiRateLimitRouteConfig{
			App: consts.AppAdmin, Method: "POST", Path: path, BucketGroup: "admin-login",
			IP: model.ApiRateLimitBucket{Rate: 1.0 / 6, Burst: 10},
		})
	}
}

func newApiRateLimitRuntime(config *model.ApiRateLimitConfig) *apiRateLimitRuntime {
	runtime := &apiRateLimitRuntime{
		config:        config,
		defaults:      make(map[string]model.ApiRateLimitApplication, len(config.Defaults)),
		rules:         make(map[string]model.ApiRateLimitRule),
		yamlRules:     make(map[string]model.ApiRateLimitRule),
		databaseRules: make(map[string]model.ApiRateLimitRule),
		tiers:         make(map[string]model.ApiRateLimitTier),
		yamlTiers:     make(map[string]model.ApiRateLimitTier),
		databaseTiers: make(map[string]model.ApiRateLimitTier),
		tierRules:     make(map[string]model.ApiRateLimitTierRule),
		roles:         make(map[int64]string),
		members:       make(map[int64]string),
		stats:         make(map[string]*apiRateLimitCounters),
	}
	for app, defaults := range config.Defaults {
		runtime.defaults[app] = defaults
	}
	runtime.stats[consts.AppAdmin] = &apiRateLimitCounters{}
	runtime.stats[consts.AppApi] = &apiRateLimitCounters{}
	for _, tier := range config.Tiers {
		tier.Key = strings.TrimSpace(tier.Key)
		tier.Name = strings.TrimSpace(tier.Name)
		runtime.yamlTiers[tier.Key] = tier
		runtime.tiers[tier.Key] = tier
	}
	for _, rule := range config.Routes {
		enabled := rule.Enabled == nil || *rule.Enabled
		app := strings.ToLower(strings.TrimSpace(rule.App))
		method := strings.ToUpper(strings.TrimSpace(rule.Method))
		path := normalizeApiRateLimitPath(strings.TrimSpace(rule.Path))
		key, err := apiRateLimitRuleKey(app, method, path)
		if err != nil {
			continue
		}
		defaultRule := model.ApiRateLimitRule{
			App:         app,
			Method:      method,
			Path:        path,
			Enabled:     enabled,
			IPRate:      rule.IP.Rate,
			IPBurst:     rule.IP.Burst,
			BucketGroup: strings.TrimSpace(rule.BucketGroup),
		}
		runtime.yamlRules[key] = defaultRule
		runtime.rules[key] = defaultRule
	}
	return runtime
}

func loadApiRateLimitOverrides(tx gdb.TX, runtime *apiRateLimitRuntime) error {
	var in model.ApiRateLimitOverrides
	revision, err := readApiRateLimitRevision(tx.Model(apiRateLimitRevisionTable))
	if err != nil {
		return err
	}
	runtime.revision = revision
	settings, err := tx.Model(apiRateLimitSettingsTable).Where("id", 1).One()
	if err != nil {
		return gerror.Wrap(err, "加载 API 限速总设置失败，请先执行限速升级 SQL")
	}
	if value := settings["enabled"]; value != nil && !value.IsNil() {
		enabled := value.Bool()
		in.Settings.Enabled = &enabled
	}
	if value := settings["trusted_proxies"]; value != nil && !value.IsNil() {
		var proxies []string
		if err := json.Unmarshal([]byte(value.String()), &proxies); err != nil {
			return gerror.Wrap(err, "解析 API 限速可信代理配置失败")
		}
		in.Settings.TrustedProxies = &proxies
	}
	for _, query := range []struct {
		table  string
		target any
	}{
		{apiRateLimitRulesTable, &in.Rules},
		{apiRateLimitTiersTable, &in.Tiers},
		{apiRateLimitTierRulesTable, &in.TierRules},
		{apiRateLimitRolesTable, &in.RoleBindings},
		{apiRateLimitMembersTable, &in.MemberBindings},
	} {
		if err := tx.Model(query.table).Scan(query.target); err != nil {
			return gerror.Wrapf(err, "加载限速策略表 %s 失败，请先执行限速升级 SQL", query.table)
		}
	}
	return runtime.applyOverrides(&in)
}

func readApiRateLimitRevision(query *gdb.Model) (uint64, error) {
	row, err := query.Fields("revision").Where("id", 1).One()
	if err != nil {
		return 0, gerror.Wrap(err, "加载 API 限速版本失败，请检查数据库及限速升级 SQL")
	}
	if value := row["revision"]; value != nil && value.Uint64() > 0 {
		return value.Uint64(), nil
	}
	return 0, gerror.New("限速策略版本记录缺失或无效，请检查升级 SQL")
}

func (runtime *apiRateLimitRuntime) applyOverrides(in *model.ApiRateLimitOverrides) error {
	runtime.settings = cloneApiRateLimitSettings(in.Settings)
	for _, rule := range in.Rules {
		rule.App = strings.ToLower(strings.TrimSpace(rule.App))
		rule.Method = strings.ToUpper(strings.TrimSpace(rule.Method))
		rule.Path = normalizeApiRateLimitPath(strings.TrimSpace(rule.Path))
		rule.BucketGroup = strings.TrimSpace(rule.BucketGroup)
		key, err := apiRateLimitRuleKey(rule.App, rule.Method, rule.Path)
		if err != nil {
			return err
		}
		runtime.databaseRules[key] = rule
		runtime.rules[key] = rule
	}
	for _, tier := range in.Tiers {
		tier.Key = strings.TrimSpace(tier.Key)
		runtime.databaseTiers[tier.Key] = tier
		runtime.tiers[tier.Key] = tier
	}
	for _, rule := range in.TierRules {
		key, err := apiRateLimitRuleKey(rule.App, rule.Method, rule.Path)
		if err != nil {
			return err
		}
		runtime.tierRules[rule.TierKey+"\x00"+key] = rule
	}
	for _, binding := range in.RoleBindings {
		runtime.roles[binding.RoleID] = binding.TierKey
	}
	for _, binding := range in.MemberBindings {
		runtime.members[binding.MemberID] = binding.TierKey
	}
	// 同一 Redis 桶只允许一组速率与容量，防止不同路由交替修改桶的补充速度。
	groups := make(map[[3]string]model.ApiRateLimitBucket)
	for _, rule := range runtime.rules {
		effective, bucket, found := apiRateLimitIPBucket(runtime, rule.App, rule.Method, rule.Path)
		if !found || effective.BucketGroup == "" {
			continue
		}
		key := [3]string{rule.App, rule.Method, effective.BucketGroup}
		if previous, exists := groups[key]; exists && previous != bucket {
			return gerror.Newf("%s %s 的 IP 桶组 %s 必须使用相同的速率和突发容量", rule.App, rule.Method, effective.BucketGroup)
		}
		groups[key] = bucket
	}
	return nil
}

func cloneApiRateLimitSettings(settings model.ApiRateLimitSettings) model.ApiRateLimitSettings {
	if settings.Enabled != nil {
		enabled := *settings.Enabled
		settings.Enabled = &enabled
	}
	if settings.TrustedProxies != nil {
		proxies := append([]string{}, (*settings.TrustedProxies)...)
		settings.TrustedProxies = &proxies
	}
	return settings
}

func apiRateLimitRuleKey(app, method, path string) (string, error) {
	app = strings.ToLower(strings.TrimSpace(app))
	method = strings.ToUpper(strings.TrimSpace(method))
	path = normalizeApiRateLimitPath(strings.TrimSpace(path))
	if app != consts.AppAdmin && app != consts.AppApi {
		return "", gerror.New("限速应用仅支持 admin 或 api")
	}
	if strings.ContainsAny(app+method+path, "\x00") || method == "" || path == "" || !strings.HasPrefix(path, "/") || strings.Contains(path, "?") || strings.Contains(path, "#") || strings.Contains(path, "..") || strings.Contains(path, "*") {
		return "", gerror.New("限速规则需使用 HTTP 方法和以 / 开头的精确路径")
	}
	return app + "\x00" + method + "\x00" + path, nil
}

func normalizeApiRateLimitPath(path string) string {
	if path == "" || path == "/" {
		return "/"
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		return "/"
	}
	return path
}

func (s *sSysApiRateLimit) snapshot() *apiRateLimitRuntime {
	if runtime := s.current.Load(); runtime != nil {
		return runtime
	}
	return nil
}

// storeRuntime 原子替换本机策略快照，并同步发布可信代理，保证限速、日志、黑名单和发码限流使用同一份来源。
func (s *sSysApiRateLimit) storeRuntime(runtime *apiRateLimitRuntime) {
	s.current.Store(runtime)
	if runtime != nil {
		ratelimit.SetEffectiveTrustedProxies(runtime.trustedProxies())
	}
}

func (s *sSysApiRateLimit) CheckIP(ctx context.Context, app, method, requestPath, remoteIP, forwardedFor string) (*model.ApiRateLimitDecision, error) {
	runtime := s.snapshot()
	if runtime == nil || !runtime.enabled() {
		return nil, nil
	}
	path := apiRateLimitPath(requestPath, app)
	rule, bucket, found := apiRateLimitIPBucket(runtime, app, method, path)
	if !found {
		return nil, nil
	}
	clientIP := ratelimit.ResolveClientIP(remoteIP, forwardedFor, runtime.trustedProxies())
	key := apiRateLimitBucketKey(runtime.revision, app, method, path, rule.BucketGroup, "ip", clientIP)
	result, err := s.allowBucket(ctx, key, bucket.Rate, bucket.Burst)
	if err != nil {
		runtime.appStats(app).unavailable.Add(1)
		g.Log().Warningf(ctx, "API限速存储不可用 app:%s method:%s path:%s revision:%d", app, method, path, runtime.revision)
		return nil, err
	}
	if !result.Allowed {
		runtime.appStats(app).limited.Add(1)
		return &model.ApiRateLimitDecision{Allowed: false, RetryAfterMS: result.RetryAfterMS}, nil
	}
	runtime.appStats(app).allowed.Add(1)
	return &model.ApiRateLimitDecision{Allowed: true}, nil
}

func (s *sSysApiRateLimit) CheckAdminIdentity(ctx context.Context, user *model.Identity, method, requestPath string) (*model.ApiRateLimitDecision, error) {
	runtime := s.snapshot()
	if runtime == nil || !runtime.enabled() || user == nil || user.App != consts.AppAdmin || user.Id <= 0 {
		return nil, nil
	}
	app := consts.AppAdmin
	path := apiRateLimitPath(requestPath, app)
	_, bucket, tierKey, found := apiRateLimitIdentityBucket(runtime, user, method, path, func() bool {
		return service.AdminMember().VerifySuperId(ctx, user.Id)
	})
	if !found {
		return nil, nil
	}
	key := apiRateLimitBucketKey(runtime.revision, app, method, path, "", "member:"+tierKey, fmt.Sprint(user.Id))
	result, err := s.allowBucket(ctx, key, bucket.Rate, bucket.Burst)
	if err != nil {
		runtime.appStats(app).unavailable.Add(1)
		g.Log().Warningf(ctx, "后台身份限速存储不可用 method:%s path:%s revision:%d", method, path, runtime.revision)
		return nil, err
	}
	if !result.Allowed {
		runtime.appStats(app).limited.Add(1)
		return &model.ApiRateLimitDecision{Allowed: false, RetryAfterMS: result.RetryAfterMS}, nil
	}
	runtime.appStats(app).allowed.Add(1)
	return &model.ApiRateLimitDecision{Allowed: true}, nil
}

func apiRateLimitIPBucket(runtime *apiRateLimitRuntime, app, method, path string) (model.ApiRateLimitRule, model.ApiRateLimitBucket, bool) {
	key, err := apiRateLimitRuleKey(app, method, path)
	if err != nil {
		return model.ApiRateLimitRule{}, model.ApiRateLimitBucket{}, false
	}
	rule, hasRule := runtime.rules[key]
	if hasRule && !rule.Enabled {
		return rule, model.ApiRateLimitBucket{}, false
	}
	if !hasRule {
		rule = model.ApiRateLimitRule{App: app, Method: method, Path: path, Enabled: true}
	}
	defaultRule, hasDefault := runtime.yamlRules[key]
	if hasDefault && rule.BucketGroup == "" {
		rule.BucketGroup = defaultRule.BucketGroup
	}
	if rule.IPRate > 0 && rule.IPBurst > 0 {
		return rule, model.ApiRateLimitBucket{Rate: rule.IPRate, Burst: rule.IPBurst}, true
	}
	if hasDefault && defaultRule.IPRate > 0 && defaultRule.IPBurst > 0 {
		return rule, model.ApiRateLimitBucket{Rate: defaultRule.IPRate, Burst: defaultRule.IPBurst}, true
	}
	defaults, ok := runtime.defaults[app]
	if !ok || defaults.IP == nil {
		return model.ApiRateLimitRule{}, model.ApiRateLimitBucket{}, false
	}
	return rule, *defaults.IP, true
}

func apiRateLimitIdentityBucket(runtime *apiRateLimitRuntime, user *model.Identity, method, path string, isSuperAdmin func() bool) (model.ApiRateLimitRule, model.ApiRateLimitBucket, string, bool) {
	key, err := apiRateLimitRuleKey(consts.AppAdmin, method, path)
	if err != nil {
		return model.ApiRateLimitRule{}, model.ApiRateLimitBucket{}, "", false
	}
	tierKey := ""
	if assigned, ok := runtime.members[user.Id]; ok {
		tierKey = assigned
	} else if isSuperAdmin() {
		tierKeys := make([]string, 0, len(runtime.tiers))
		for key := range runtime.tiers {
			tierKeys = append(tierKeys, key)
		}
		sort.Strings(tierKeys)
		for _, key := range tierKeys {
			if runtime.tiers[key].SuperAdmin {
				tierKey = key
				break
			}
		}
		if tierKey == "" {
			tierKey = "__superadmin__"
		}
	} else if assigned, ok := runtime.roles[user.RoleId]; ok {
		tierKey = assigned
	}

	var tier model.ApiRateLimitTier
	if tierKey == "__superadmin__" {
		tier = model.ApiRateLimitTier{Key: tierKey}
	} else if tierKey != "" {
		var ok bool
		tier, ok = runtime.tiers[tierKey]
		if !ok {
			tierKey = ""
		}
	}
	defaults := runtime.defaults[consts.AppAdmin]
	bucket := model.ApiRateLimitBucket{}
	if tierKey == "__superadmin__" {
		if defaults.SuperAdmin != nil {
			bucket = *defaults.SuperAdmin
		}
	} else if tierKey != "" {
		bucket = model.ApiRateLimitBucket{Rate: tier.Rate, Burst: tier.Burst}
		if bucket.Rate <= 0 && defaults.Identity != nil {
			bucket.Rate = defaults.Identity.Rate
		}
		if bucket.Burst <= 0 && defaults.Identity != nil {
			bucket.Burst = defaults.Identity.Burst
		}
	} else if defaults.Identity != nil {
		bucket = *defaults.Identity
	}
	if tierKey != "" {
		if override, ok := runtime.tierRules[tierKey+"\x00"+key]; ok {
			if override.Rate > 0 {
				bucket.Rate = override.Rate
			}
			if override.Burst > 0 {
				bucket.Burst = override.Burst
			}
		}
	}
	if bucket.Rate <= 0 || bucket.Burst <= 0 {
		return model.ApiRateLimitRule{}, model.ApiRateLimitBucket{}, "", false
	}
	return model.ApiRateLimitRule{App: consts.AppAdmin, Method: method, Path: path, Enabled: true}, bucket, tierKey, true
}

func apiRateLimitPath(path, app string) string {
	prefixVar, _ := g.Cfg().Get(context.Background(), "router."+app+".prefix", "/"+app)
	prefix := prefixVar.String()
	prefix = "/" + strings.Trim(prefix, "/")
	if prefix != "/" && strings.HasPrefix(path, prefix+"/") {
		return normalizeApiRateLimitPath(strings.TrimPrefix(path, prefix))
	}
	if path == prefix {
		return "/"
	}
	return normalizeApiRateLimitPath(path)
}

func apiRateLimitBucketKey(revision uint64, app, method, path, group, dimension, value string) string {
	if group != "" {
		path = "group:" + group
	}
	fingerprint := sha256.Sum256([]byte(value))
	return fmt.Sprintf("v%d:%s:%s:%s:%s:%s", revision, app, method, path, dimension, hex.EncodeToString(fingerprint[:]))
}

func (runtime *apiRateLimitRuntime) enabled() bool {
	if override := runtime.settings.Enabled; override != nil {
		return *override
	}
	return runtime.config.Enabled
}

func (runtime *apiRateLimitRuntime) trustedProxies() []string {
	if override := runtime.settings.TrustedProxies; override != nil {
		return *override
	}
	return runtime.config.TrustedProxies
}

func (runtime *apiRateLimitRuntime) appStats(app string) *apiRateLimitCounters {
	if counter, ok := runtime.stats[app]; ok {
		return counter
	}
	return &apiRateLimitCounters{}
}

// GetSnapshot returns the persisted rule set and YAML defaults for administration.
func (s *sSysApiRateLimit) GetSnapshot(ctx context.Context) (*model.ApiRateLimitSnapshot, error) {
	runtime := s.snapshot()
	if runtime == nil {
		return nil, gerror.New("API 限速尚未初始化")
	}
	snapshot := &model.ApiRateLimitSnapshot{
		ApiRateLimitOverrides: model.ApiRateLimitOverrides{
			Revision:       runtime.revision,
			Settings:       cloneApiRateLimitSettings(runtime.settings),
			Rules:          make([]model.ApiRateLimitRule, 0, len(runtime.databaseRules)),
			Tiers:          make([]model.ApiRateLimitTier, 0, len(runtime.databaseTiers)),
			TierRules:      make([]model.ApiRateLimitTierRule, 0, len(runtime.tierRules)),
			RoleBindings:   make([]model.ApiRateLimitRoleBinding, 0, len(runtime.roles)),
			MemberBindings: make([]model.ApiRateLimitMemberBinding, 0, len(runtime.members)),
		},
		Enabled:               runtime.enabled(),
		TrustedProxies:        append([]string{}, runtime.trustedProxies()...),
		DefaultEnabled:        runtime.config.Enabled,
		DefaultTrustedProxies: append([]string{}, runtime.config.TrustedProxies...),
		Defaults:              make(map[string]model.ApiRateLimitApplication, len(runtime.defaults)),
		DefaultRules:          make([]model.ApiRateLimitRule, 0, len(runtime.yamlRules)),
		DefaultTiers:          make([]model.ApiRateLimitTier, 0, len(runtime.yamlTiers)),
		Stats:                 make([]model.ApiRateLimitStats, 0, len(runtime.stats)),
	}
	for app, defaults := range runtime.defaults {
		snapshot.Defaults[app] = defaults
	}
	for _, rule := range runtime.yamlRules {
		snapshot.DefaultRules = append(snapshot.DefaultRules, rule)
	}
	for _, rule := range runtime.databaseRules {
		snapshot.Rules = append(snapshot.Rules, rule)
	}
	for _, tier := range runtime.yamlTiers {
		snapshot.DefaultTiers = append(snapshot.DefaultTiers, tier)
	}
	for _, tier := range runtime.databaseTiers {
		snapshot.Tiers = append(snapshot.Tiers, tier)
	}
	for _, rule := range runtime.tierRules {
		snapshot.TierRules = append(snapshot.TierRules, rule)
	}
	for roleID, tierKey := range runtime.roles {
		snapshot.RoleBindings = append(snapshot.RoleBindings, model.ApiRateLimitRoleBinding{RoleID: roleID, TierKey: tierKey})
	}
	for memberID, tierKey := range runtime.members {
		snapshot.MemberBindings = append(snapshot.MemberBindings, model.ApiRateLimitMemberBinding{MemberID: memberID, TierKey: tierKey})
	}
	for app, counter := range runtime.stats {
		snapshot.Stats = append(snapshot.Stats, model.ApiRateLimitStats{App: app, Allowed: counter.allowed.Load(), Limited: counter.limited.Load(), Unavailable: counter.unavailable.Load()})
	}
	sort.Slice(snapshot.Rules, func(i, j int) bool {
		return snapshot.Rules[i].App+snapshot.Rules[i].Method+snapshot.Rules[i].Path < snapshot.Rules[j].App+snapshot.Rules[j].Method+snapshot.Rules[j].Path
	})
	sort.Slice(snapshot.DefaultRules, func(i, j int) bool {
		return snapshot.DefaultRules[i].App+snapshot.DefaultRules[i].Method+snapshot.DefaultRules[i].Path < snapshot.DefaultRules[j].App+snapshot.DefaultRules[j].Method+snapshot.DefaultRules[j].Path
	})
	sort.Slice(snapshot.Tiers, func(i, j int) bool { return snapshot.Tiers[i].Key < snapshot.Tiers[j].Key })
	sort.Slice(snapshot.DefaultTiers, func(i, j int) bool { return snapshot.DefaultTiers[i].Key < snapshot.DefaultTiers[j].Key })
	return snapshot, nil
}

// SaveSnapshot 提交覆盖后立即替换本机快照，再通知其他节点刷新。
func (s *sSysApiRateLimit) SaveSnapshot(ctx context.Context, in *model.ApiRateLimitOverrides) error {
	if err := s.replaceOverrides(ctx, in); err != nil {
		return err
	}
	global.PublishClusterSync(ctx, consts.ClusterSyncApiRateLimit, in.Revision+1)
	return nil
}

func (s *sSysApiRateLimit) replaceOverrides(ctx context.Context, in *model.ApiRateLimitOverrides) error {
	if in == nil {
		return gerror.New("限速策略不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.snapshot()
	if current == nil {
		return gerror.New("API 限速尚未初始化")
	}
	if err := validateApiRateLimitOverrides(in, current.yamlTiers); err != nil {
		return err
	}
	next := newApiRateLimitRuntime(current.config)
	next.revision = in.Revision + 1
	next.stats = current.stats
	if err := next.applyOverrides(in); err != nil {
		return err
	}

	var trustedProxiesJSON any
	if proxies := next.settings.TrustedProxies; proxies != nil {
		encoded, err := json.Marshal(*proxies)
		if err != nil {
			return gerror.Wrap(err, "编码 API 限速可信代理配置失败")
		}
		trustedProxiesJSON = string(encoded)
	}
	if err := g.DB().Transaction(ctx, func(_ context.Context, tx gdb.TX) error {
		// 条件更新既校验版本又串行化写入，不依赖特定方言的 SELECT FOR UPDATE。
		result, err := tx.Model(apiRateLimitRevisionTable).Where("id", 1).
			Where("revision", in.Revision).Data(g.Map{"revision": next.revision}).Update()
		if err != nil {
			return gerror.Wrap(err, "更新限速策略版本失败")
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return gerror.Wrap(err, "确认限速策略版本更新失败")
		}
		if affected != 1 {
			return gerror.New("限速策略版本已变化，请先重新加载")
		}
		for _, table := range []string{apiRateLimitSettingsTable, apiRateLimitRulesTable, apiRateLimitTierRulesTable, apiRateLimitRolesTable, apiRateLimitMembersTable, apiRateLimitTiersTable} {
			// 仅替换本模块覆盖表中的有效记录；GoFrame 不允许无条件 DELETE。
			if _, err := tx.Model(table).Where("id > ?", 0).Delete(); err != nil {
				return gerror.Wrapf(err, "清理限速策略表 %s 失败", table)
			}
		}
		settings := g.Map{"id": 1}
		if enabled := next.settings.Enabled; enabled != nil {
			settings["enabled"] = *enabled
		}
		if trustedProxiesJSON != nil {
			settings["trusted_proxies"] = trustedProxiesJSON
		}
		if len(settings) > 1 {
			if _, err := tx.Model(apiRateLimitSettingsTable).Data(settings).Insert(); err != nil {
				return gerror.Wrap(err, "保存 API 限速总设置失败")
			}
		}
		for _, rule := range in.Rules {
			if _, err := tx.Model(apiRateLimitRulesTable).Data(g.Map{"app": rule.App, "method": rule.Method, "path": rule.Path, "enabled": rule.Enabled, "ip_rate": rule.IPRate, "ip_burst": rule.IPBurst, "bucket_group": rule.BucketGroup}).Insert(); err != nil {
				return gerror.Wrap(err, "保存 API 接口限速规则失败")
			}
		}
		for _, tier := range in.Tiers {
			if _, err := tx.Model(apiRateLimitTiersTable).Data(g.Map{"tier_key": tier.Key, "name": tier.Name, "rate": tier.Rate, "burst": tier.Burst, "super_admin": tier.SuperAdmin}).Insert(); err != nil {
				return gerror.Wrap(err, "保存 API 限速档位失败")
			}
		}
		for _, rule := range in.TierRules {
			if _, err := tx.Model(apiRateLimitTierRulesTable).Data(g.Map{"tier_key": rule.TierKey, "app": rule.App, "method": rule.Method, "path": rule.Path, "rate": rule.Rate, "burst": rule.Burst}).Insert(); err != nil {
				return gerror.Wrap(err, "保存档位接口额度失败")
			}
		}
		for _, binding := range in.RoleBindings {
			if _, err := tx.Model(apiRateLimitRolesTable).Data(g.Map{"role_id": binding.RoleID, "tier_key": binding.TierKey}).Insert(); err != nil {
				return gerror.Wrap(err, "保存角色限速绑定失败")
			}
		}
		for _, binding := range in.MemberBindings {
			if _, err := tx.Model(apiRateLimitMembersTable).Data(g.Map{"member_id": binding.MemberID, "tier_key": binding.TierKey}).Insert(); err != nil {
				return gerror.Wrap(err, "保存管理员限速绑定失败")
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.storeRuntime(next)
	return nil
}

func validateApiRateLimitOverrides(in *model.ApiRateLimitOverrides, yamlTiers map[string]model.ApiRateLimitTier) error {
	if in.Revision == 0 || in.Revision >= math.MaxInt64 {
		return gerror.New("限速策略版本无效，请重新加载")
	}
	seenRules := make(map[string]struct{}, len(in.Rules))
	for i := range in.Rules {
		rule := &in.Rules[i]
		rule.App = strings.ToLower(strings.TrimSpace(rule.App))
		rule.Method = strings.ToUpper(strings.TrimSpace(rule.Method))
		rule.Path = normalizeApiRateLimitPath(strings.TrimSpace(rule.Path))
		rule.BucketGroup = strings.TrimSpace(rule.BucketGroup)
		key, err := apiRateLimitRuleKey(rule.App, rule.Method, rule.Path)
		if err != nil {
			return err
		}
		if _, ok := seenRules[key]; ok {
			return gerror.Newf("接口规则重复：%s %s %s", rule.App, rule.Method, rule.Path)
		}
		seenRules[key] = struct{}{}
		if rule.IPRate != 0 || rule.IPBurst != 0 {
			if err = validateApiRateLimitBucket(rule.IPRate, rule.IPBurst); err != nil {
				return err
			}
		}
	}
	effectiveTiers := make(map[string]model.ApiRateLimitTier, len(yamlTiers)+len(in.Tiers))
	for key, tier := range yamlTiers {
		effectiveTiers[key] = tier
	}
	seenTiers := make(map[string]struct{}, len(in.Tiers))
	for i := range in.Tiers {
		tier := &in.Tiers[i]
		tier.Key = strings.TrimSpace(tier.Key)
		tier.Name = strings.TrimSpace(tier.Name)
		if tier.Key == "" || tier.Name == "" {
			return gerror.New("限速档位标识和名称不能为空")
		}
		if strings.ContainsAny(tier.Key, "\x00") {
			return gerror.New("限速档位标识不能包含空字符")
		}
		if _, ok := seenTiers[tier.Key]; ok {
			return gerror.Newf("限速档位标识重复：%s", tier.Key)
		}
		seenTiers[tier.Key] = struct{}{}
		if err := validateApiRateLimitBucket(tier.Rate, tier.Burst); err != nil {
			return err
		}
		// 同名数据库档位是对 YAML 档位的覆盖，不是重复档位。
		effectiveTiers[tier.Key] = *tier
	}
	superAdminTiers := 0
	for _, tier := range effectiveTiers {
		if tier.SuperAdmin {
			superAdminTiers++
			if superAdminTiers > 1 {
				return gerror.New("超管专属档位只能设置一个")
			}
		}
	}
	seenTierRules := make(map[string]struct{}, len(in.TierRules))
	for i := range in.TierRules {
		rule := &in.TierRules[i]
		rule.TierKey = strings.TrimSpace(rule.TierKey)
		rule.App = strings.ToLower(strings.TrimSpace(rule.App))
		rule.Method = strings.ToUpper(strings.TrimSpace(rule.Method))
		rule.Path = normalizeApiRateLimitPath(strings.TrimSpace(rule.Path))
		if _, ok := effectiveTiers[rule.TierKey]; !ok {
			return gerror.Newf("接口限速覆盖引用了不存在的档位：%s", rule.TierKey)
		}
		if rule.App != consts.AppAdmin {
			return gerror.New("管理员身份限速档位仅适用于 admin 应用")
		}
		key, err := apiRateLimitRuleKey(rule.App, rule.Method, rule.Path)
		if err != nil {
			return err
		}
		tierRuleKey := rule.TierKey + "\x00" + key
		if _, ok := seenTierRules[tierRuleKey]; ok {
			return gerror.Newf("档位接口限速覆盖重复：%s %s %s", rule.Method, rule.Path, rule.TierKey)
		}
		seenTierRules[tierRuleKey] = struct{}{}
		if rule.Rate != 0 {
			if err := validateApiRateLimitRate(rule.Rate); err != nil {
				return err
			}
		}
		if rule.Burst != 0 {
			if err := validateApiRateLimitBurst(rule.Burst); err != nil {
				return err
			}
		}
	}
	seenRoles := make(map[int64]struct{}, len(in.RoleBindings))
	for i := range in.RoleBindings {
		binding := &in.RoleBindings[i]
		binding.TierKey = strings.TrimSpace(binding.TierKey)
		if binding.RoleID <= 0 || binding.TierKey == "" {
			return gerror.New("角色限速绑定的角色或档位无效")
		}
		if _, ok := effectiveTiers[binding.TierKey]; !ok {
			return gerror.Newf("角色绑定引用了不存在的档位：%s", binding.TierKey)
		}
		if _, ok := seenRoles[binding.RoleID]; ok {
			return gerror.Newf("角色 %d 存在重复限速绑定", binding.RoleID)
		}
		seenRoles[binding.RoleID] = struct{}{}
	}
	seenMembers := make(map[int64]struct{}, len(in.MemberBindings))
	for i := range in.MemberBindings {
		binding := &in.MemberBindings[i]
		binding.TierKey = strings.TrimSpace(binding.TierKey)
		if binding.MemberID <= 0 || binding.TierKey == "" {
			return gerror.New("管理员限速绑定的账号或档位无效")
		}
		if _, ok := effectiveTiers[binding.TierKey]; !ok {
			return gerror.Newf("管理员绑定引用了不存在的档位：%s", binding.TierKey)
		}
		if _, ok := seenMembers[binding.MemberID]; ok {
			return gerror.Newf("管理员 %d 存在重复限速绑定", binding.MemberID)
		}
		seenMembers[binding.MemberID] = struct{}{}
	}
	if in.Settings.TrustedProxies != nil {
		proxies := *in.Settings.TrustedProxies
		for i, proxy := range proxies {
			proxy = strings.TrimSpace(proxy)
			if _, _, err := net.ParseCIDR(proxy); err != nil && net.ParseIP(proxy) == nil {
				return gerror.Newf("可信代理地址无效：%s", proxy)
			}
			proxies[i] = proxy
		}
	}
	return nil
}

func validateApiRateLimitBucket(rate float64, burst int64) error {
	if err := validateApiRateLimitRate(rate); err != nil {
		return err
	}
	return validateApiRateLimitBurst(burst)
}

func validateApiRateLimitRate(rate float64) error {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || rate > apiRateLimitMaxRate {
		return gerror.New("速率必须大于 0 且不能超过系统上限")
	}
	if rate < 0.001 {
		return gerror.New("速率最小为 0.001 次/秒")
	}
	return nil
}

func validateApiRateLimitBurst(burst int64) error {
	if burst <= 0 || burst > apiRateLimitMaxBurst {
		return gerror.New("突发容量必须为正整数且不能超过系统上限")
	}
	return nil
}

// ClusterSync reloads this node after another instance publishes a newer revision.
func (s *sSysApiRateLimit) ClusterSync(ctx context.Context, message *gredis.Message) {
	if message == nil {
		g.Log().Warning(ctx, "忽略空的 API 限速集群通知")
		return
	}
	revision, err := strconv.ParseInt(strings.TrimSpace(message.Payload), 10, 64)
	if err != nil || revision <= 0 {
		g.Log().Warning(ctx, "忽略无效的 API 限速集群通知")
		return
	}
	if err = s.reload(ctx, uint64(revision), loadApiRateLimitRuntime); err != nil {
		g.Log().Errorf(ctx, "API限速集群同步失败 revision:%d err:%+v", revision, err)
	}
}

func (s *sSysApiRateLimit) reconcileRevision(ctx context.Context) {
	revision, err := readApiRateLimitRevision(g.DB().Model(apiRateLimitRevisionTable).Ctx(ctx))
	if err == nil {
		err = s.reload(ctx, revision, loadApiRateLimitRuntime)
	}
	if err != nil {
		g.Log().Warningf(ctx, "校准 API 限速版本失败：%+v", err)
	}
}

func (s *sSysApiRateLimit) reload(ctx context.Context, expected uint64, load func(context.Context) (*apiRateLimitRuntime, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.snapshot()
	if current != nil && expected <= current.revision {
		return nil
	}
	runtime, err := load(ctx)
	if err != nil {
		return err
	}
	if runtime.revision < expected {
		return gerror.Newf("本地策略版本 %d 小于通知版本 %d", runtime.revision, expected)
	}
	if current != nil {
		runtime.stats = current.stats
	}
	s.storeRuntime(runtime)
	return nil
}
