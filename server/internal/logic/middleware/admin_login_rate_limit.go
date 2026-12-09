package middleware

import (
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"hotgo/internal/library/hgrds/ratelimit"
)

// AdminLoginRateLimit 保留旧路由调用兼容，只限制后台账号和手机号登录接口。
func (s *sMiddleware) AdminLoginRateLimit(r *ghttp.Request) {
	prefix := g.Cfg().MustGet(r.Context(), "router.admin.prefix", "/admin").String()
	if !isAdminLoginRateLimitRequest(r.Method, r.URL.Path, prefix) {
		r.Middleware.Next()
		return
	}
	s.AdminRateLimitIP(r)
}

func isAdminLoginRateLimitRequest(method, path, adminPrefix string) bool {
	if method != http.MethodPost {
		return false
	}
	prefix := "/" + strings.Trim(adminPrefix, "/")
	if prefix == "/" {
		prefix = ""
	}
	return path == prefix+"/site/accountLogin" || path == prefix+"/site/mobileLogin"
}

func resolveAdminLoginClientIP(remoteIP, forwardedFor string, trustedProxies []string) string {
	return ratelimit.ResolveClientIP(remoteIP, forwardedFor, trustedProxies)
}
