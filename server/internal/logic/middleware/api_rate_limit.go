package middleware

import (
	"net/http"
	"strconv"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"
	"hotgo/internal/consts"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/response"
	"hotgo/internal/model"
	"hotgo/internal/service"
)

// AdminRateLimitIP 在后台 API 进入鉴权链前应用来源 IP 限速。
func (s *sMiddleware) AdminRateLimitIP(r *ghttp.Request) {
	if !applyApiRateLimit(r, consts.AppAdmin) {
		return
	}
	r.Middleware.Next()
}

// ApiRateLimitIP 在普通 API 和健康检查进入业务前应用来源 IP 限速。
func (s *sMiddleware) ApiRateLimitIP(r *ghttp.Request) {
	if !applyApiRateLimit(r, consts.AppApi) {
		return
	}
	r.Middleware.Next()
}

func applyApiRateLimit(r *ghttp.Request, app string) bool {
	decision, err := service.SysApiRateLimit().CheckIP(
		r.Context(), app, r.Method, apiRateLimitRoutePath(r), r.GetRemoteIp(), r.Header.Get("X-Forwarded-For"),
	)
	return applyApiRateLimitDecision(r, decision, err)
}

func applyAdminIdentityRateLimit(r *ghttp.Request) bool {
	decision, err := service.SysApiRateLimit().CheckAdminIdentity(
		r.Context(), contexts.GetUser(r.Context()), r.Method, apiRateLimitRoutePath(r),
	)
	return applyApiRateLimitDecision(r, decision, err)
}

// 参数化接口按注册路径计数，不能通过更换路径参数获得另一个桶。
func apiRateLimitRoutePath(r *ghttp.Request) string {
	if handler := r.GetServeHandler(); handler != nil && handler.Handler.Router != nil {
		return handler.Handler.Router.Uri
	}
	return r.URL.Path
}

func applyApiRateLimitDecision(r *ghttp.Request, decision *model.ApiRateLimitDecision, err error) bool {
	if err != nil {
		writeApiRateLimitResponse(r, http.StatusServiceUnavailable, 1, "限速服务暂不可用，请稍后重试")
		return false
	}
	if decision == nil || decision.Allowed {
		return true
	}
	writeApiRateLimitResponse(r, http.StatusTooManyRequests, retryAfterSeconds(decision.RetryAfterMS), "请求过于频繁，请稍后重试")
	return false
}

func retryAfterSeconds(retryAfterMS int64) int {
	if retryAfterMS <= 0 {
		return 1
	}
	seconds := retryAfterMS / 1000
	if retryAfterMS%1000 != 0 {
		seconds++
	}
	maxInt := int64(^uint(0) >> 1)
	if seconds > maxInt {
		return int(maxInt)
	}
	return int(seconds)
}

func writeApiRateLimitResponse(r *ghttp.Request, status, retryAfter int, message string) {
	r.Response.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	r.Response.WriteHeader(status)
	response.JsonExit(r, gcode.CodeNil.Code(), message)
}
