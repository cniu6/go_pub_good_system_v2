package middleware

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/model"
	"hotgo/internal/service"
)

func TestAdminLoginRateLimitHTTPResponse(t *testing.T) {
	ctx := context.Background()
	config := g.Cfg()
	originalAdapter := config.GetAdapter()
	config.SetAdapter(&adminLoginTestConfigAdapter{
		fallback: originalAdapter,
		values: map[string]any{
			"router.admin.prefix":                        "/ops-console",
			"router.admin.loginRateLimit.enabled":        true,
			"router.admin.loginRateLimit.maxRequests":    10,
			"router.admin.loginRateLimit.windowSeconds":  60,
			"router.admin.loginRateLimit.trustedProxies": []string{},
		},
	})
	defer config.SetAdapter(originalAdapter)

	service.RegisterSysApiRateLimit(&adminLoginRateLimitTestService{})
	defer service.RegisterSysApiRateLimit(&adminLoginRateLimitTestService{})

	server := g.Server(fmt.Sprintf("admin-login-rate-limit-test-%d", time.Now().UnixNano()))
	server.SetPort(0)
	server.SetDumpRouterMap(false)
	middleware := NewMiddleware()
	server.BindMiddleware("/*any", middleware.AdminLoginRateLimit, middleware.ResponseHandler)
	server.Group("/ops-console", func(group *ghttp.RouterGroup) {
		group.POST("/site/accountLogin", func(r *ghttp.Request) {
			r.Response.Write("login handler")
		})
		group.POST("/site/mobileLogin", func(r *ghttp.Request) {
			r.Response.Write("login handler")
		})
		group.POST("/member/edit", func(r *ghttp.Request) {
			r.Response.Write("admin handler")
		})
	})
	server.Start()
	defer server.Shutdown()

	client := &http.Client{Timeout: 5 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", server.GetListenedPort())
	for attempt := 1; attempt <= 10; attempt++ {
		loginPath := "/ops-console/site/accountLogin"
		if attempt%2 == 0 {
			loginPath = "/ops-console/site/mobileLogin"
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+loginPath, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("login attempt %d: %v", attempt, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if response.StatusCode != http.StatusOK || string(body) != "login handler" {
			t.Fatalf("login attempt %d: status=%d body=%q", attempt, response.StatusCode, body)
		}
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/ops-console/site/mobileLogin", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("11th login status=%d, want %d body=%q", response.StatusCode, http.StatusTooManyRequests, body)
	}
	if response.Header.Get("Retry-After") == "" {
		t.Fatal("rate-limited response is missing Retry-After")
	}
	for _, field := range []string{`"code":`, `"message":`, `"timestamp":`, `"traceID":`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("rate-limited JSON missing %s: %s", field, body)
		}
	}

	request, err = http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/ops-console/member/edit", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr = io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusOK || string(body) != "admin handler" {
		t.Fatalf("non-login admin request should not hit login limit: status=%d body=%q", response.StatusCode, body)
	}
}

type adminLoginRateLimitTestService struct {
	mu             sync.Mutex
	loginAttempts  int
}

func (s *adminLoginRateLimitTestService) Init(context.Context) error { return nil }

func (s *adminLoginRateLimitTestService) CheckIP(_ context.Context, _, _, path, _, _ string) (*model.ApiRateLimitDecision, error) {
	if !strings.HasSuffix(path, "/site/accountLogin") && !strings.HasSuffix(path, "/site/mobileLogin") {
		return &model.ApiRateLimitDecision{Allowed: true}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginAttempts++
	return &model.ApiRateLimitDecision{Allowed: s.loginAttempts <= 10, RetryAfterMS: 60_000}, nil
}

func (*adminLoginRateLimitTestService) CheckAdminIdentity(context.Context, *model.Identity, string, string) (*model.ApiRateLimitDecision, error) {
	return nil, nil
}

func (*adminLoginRateLimitTestService) GetSnapshot(context.Context) (*model.ApiRateLimitSnapshot, error) {
	return nil, nil
}

func (*adminLoginRateLimitTestService) SaveSnapshot(context.Context, *model.ApiRateLimitOverrides) error {
	return nil
}

func (*adminLoginRateLimitTestService) ClusterSync(context.Context, *gredis.Message) {}

type adminLoginTestConfigAdapter struct {
	fallback gcfg.Adapter
	values   map[string]any
}

func (a *adminLoginTestConfigAdapter) Available(ctx context.Context, resource ...string) bool {
	return a.fallback.Available(ctx, resource...)
}

func (a *adminLoginTestConfigAdapter) Get(ctx context.Context, pattern string) (any, error) {
	if value, ok := a.values[pattern]; ok {
		return value, nil
	}
	return a.fallback.Get(ctx, pattern)
}

func (a *adminLoginTestConfigAdapter) Data(ctx context.Context) (map[string]any, error) {
	return a.fallback.Data(ctx)
}


func TestIsAdminLoginRateLimitRequest(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		adminPrefix string
		want        bool
	}{
		{name: "account login", method: http.MethodPost, path: "/ops-console/site/accountLogin", adminPrefix: "/ops-console", want: true},
		{name: "mobile login", method: http.MethodPost, path: "/ops-console/site/mobileLogin", adminPrefix: "/ops-console/", want: true},
		{name: "login requires post", method: http.MethodGet, path: "/ops-console/site/accountLogin", adminPrefix: "/ops-console", want: false},
		{name: "site config is not limited", method: http.MethodPost, path: "/ops-console/site/config", adminPrefix: "/ops-console", want: false},
		{name: "other admin api is not limited", method: http.MethodPost, path: "/ops-console/member/list", adminPrefix: "/ops-console", want: false},
		{name: "wrong prefix is not limited", method: http.MethodPost, path: "/other/site/accountLogin", adminPrefix: "/ops-console", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isAdminLoginRateLimitRequest(test.method, test.path, test.adminPrefix); got != test.want {
				t.Fatalf("isAdminLoginRateLimitRequest()=%v, want %v", got, test.want)
			}
		})
	}
}

func TestResolveAdminLoginClientIP(t *testing.T) {
	tests := []struct {
		name           string
		remoteIP       string
		forwardedFor   string
		trustedProxies []string
		want           string
	}{
		{
			name:         "ignore forwarded header from an untrusted peer",
			remoteIP:     "203.0.113.10",
			forwardedFor: "198.51.100.8",
			want:         "203.0.113.10",
		},
		{
			name:           "resolve client behind a trusted proxy",
			remoteIP:       "127.0.0.1",
			forwardedFor:   "198.51.100.8",
			trustedProxies: []string{"127.0.0.1/32"},
			want:           "198.51.100.8",
		},
		{
			name:           "stop at the first untrusted hop from the right",
			remoteIP:       "127.0.0.1",
			forwardedFor:   "203.0.113.66, 198.51.100.8",
			trustedProxies: []string{"127.0.0.1/32", "198.51.100.0/24"},
			want:           "203.0.113.66",
		},
		{
			name:           "ignore invalid forwarded chain",
			remoteIP:       "127.0.0.1",
			forwardedFor:   "not-an-ip",
			trustedProxies: []string{"127.0.0.1/32"},
			want:           "127.0.0.1",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveAdminLoginClientIP(test.remoteIP, test.forwardedFor, test.trustedProxies); got != test.want {
				t.Fatalf("resolveAdminLoginClientIP()=%q, want %q", got, test.want)
			}
		})
	}
}
