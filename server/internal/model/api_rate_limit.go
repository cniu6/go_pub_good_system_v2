package model

// ApiRateLimitBucket 表示令牌桶持续速率与突发容量。
type ApiRateLimitBucket struct {
	Rate  float64 `json:"rate" yaml:"rate"`
	Burst int64   `json:"burst" yaml:"burst"`
}

// ApiRateLimitDecision 是限速业务服务返回给 HTTP 中间件的策略决策。
type ApiRateLimitDecision struct {
	Allowed      bool
	RetryAfterMS int64
}

// ApiRateLimitApplication 保存一个应用的 IP 与后台身份默认额度。
type ApiRateLimitApplication struct {
	IP         *ApiRateLimitBucket `json:"ip,omitempty" yaml:"ip"`
	Identity   *ApiRateLimitBucket `json:"identity,omitempty" yaml:"identity"`
	SuperAdmin *ApiRateLimitBucket `json:"superAdmin,omitempty" yaml:"superAdmin"`
}

// ApiRateLimitRouteConfig 是配置文件中的精确路由默认覆盖。
type ApiRateLimitRouteConfig struct {
	App         string             `json:"app" yaml:"app"`
	Method      string             `json:"method" yaml:"method"`
	Path        string             `json:"path" yaml:"path"`
	Enabled     *bool              `json:"enabled" yaml:"enabled"`
	IP          ApiRateLimitBucket `json:"ip" yaml:"ip"`
	BucketGroup string             `json:"bucketGroup" yaml:"bucketGroup"`
}

// ApiRateLimitConfig 是服务启动时读取的 YAML 默认策略。
type ApiRateLimitConfig struct {
	Enabled        bool                               `json:"enabled" yaml:"enabled"`
	TrustedProxies []string                           `json:"trustedProxies" yaml:"trustedProxies"`
	Defaults       map[string]ApiRateLimitApplication `json:"defaults" yaml:"defaults"`
	Tiers          []ApiRateLimitTier                 `json:"tiers" yaml:"tiers"`
	Routes         []ApiRateLimitRouteConfig          `json:"routes" yaml:"routes"`
}

// ApiRateLimitRule 是一个精确 API 的 IP 限速覆盖。
type ApiRateLimitRule struct {
	App         string  `json:"app"`
	Method      string  `json:"method"`
	Path        string  `json:"path"`
	Enabled     bool    `json:"enabled"`
	IPRate      float64 `json:"ipRate"`
	IPBurst     int64   `json:"ipBurst"`
	BucketGroup string  `json:"bucketGroup"`
}

// ApiRateLimitTier 是管理员身份的可复用速度档位。
type ApiRateLimitTier struct {
	Key        string  `json:"key" orm:"tier_key"`
	Name       string  `json:"name"`
	Rate       float64 `json:"rate"`
	Burst      int64   `json:"burst"`
	SuperAdmin bool    `json:"superAdmin"`
}

// ApiRateLimitTierRule 是某档位对精确路由的身份额度覆盖；rate 或 burst 为 0 时继承低优先级值。
type ApiRateLimitTierRule struct {
	TierKey string  `json:"tierKey"`
	App     string  `json:"app"`
	Method  string  `json:"method"`
	Path    string  `json:"path"`
	Rate    float64 `json:"rate"`
	Burst   int64   `json:"burst"`
}

// ApiRateLimitRoleBinding 将管理员角色绑定到限速档位。
type ApiRateLimitRoleBinding struct {
	RoleID  int64  `json:"roleId"`
	TierKey string `json:"tierKey"`
}

// ApiRateLimitMemberBinding 将单个管理员绑定到限速档位。
type ApiRateLimitMemberBinding struct {
	MemberID int64  `json:"memberId"`
	TierKey  string `json:"tierKey"`
}

// ApiRateLimitStats 是当前进程按应用聚合的低基数计数。
type ApiRateLimitStats struct {
	App         string `json:"app"`
	Allowed     uint64 `json:"allowed"`
	Limited     uint64 `json:"limited"`
	Unavailable uint64 `json:"unavailable"`
}

// ApiRateLimitSettings 为可选的数据库全局覆盖；nil 表示继承部署配置，空代理列表表示显式不信任任何代理。
type ApiRateLimitSettings struct {
	Enabled        *bool     `json:"enabled"`
	TrustedProxies *[]string `json:"trustedProxies"`
}

// ApiRateLimitOverrides 是管理端可写的策略，不接受客户端提交 YAML 默认或统计。
type ApiRateLimitOverrides struct {
	Revision       uint64                      `json:"revision"`
	Settings       ApiRateLimitSettings        `json:"settings"`
	Rules          []ApiRateLimitRule          `json:"rules"`
	Tiers          []ApiRateLimitTier          `json:"tiers"`
	TierRules      []ApiRateLimitTierRule      `json:"tierRules"`
	RoleBindings   []ApiRateLimitRoleBinding   `json:"roleBindings"`
	MemberBindings []ApiRateLimitMemberBinding `json:"memberBindings"`
}

// ApiRateLimitSnapshot 同时展示可写覆盖、有效全局设置、只读部署默认和本节点统计。
type ApiRateLimitSnapshot struct {
	ApiRateLimitOverrides
	Enabled               bool                               `json:"enabled"`
	TrustedProxies        []string                           `json:"trustedProxies"`
	DefaultEnabled        bool                               `json:"defaultEnabled"`
	DefaultTrustedProxies []string                           `json:"defaultTrustedProxies"`
	Defaults              map[string]ApiRateLimitApplication `json:"defaults"`
	DefaultRules          []ApiRateLimitRule                 `json:"defaultRules"`
	DefaultTiers          []ApiRateLimitTier                 `json:"defaultTiers"`
	Stats                 []ApiRateLimitStats                `json:"stats"`
}
