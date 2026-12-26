package middleware

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
)

func startCORSMiddlewareServer(t *testing.T, yamlContent string) string {
	t.Helper()
	adapter, err := gcfg.NewAdapterContent(yamlContent)
	if err != nil {
		t.Fatalf("NewAdapterContent failed: %v", err)
	}
	cfg := g.Cfg()
	original := cfg.GetAdapter()
	cfg.SetAdapter(adapter)
	t.Cleanup(func() { cfg.SetAdapter(original) })

	server := g.Server(fmt.Sprintf("cors-middleware-test-%d", time.Now().UnixNano()))
	server.SetAddr("127.0.0.1:0")
	server.SetDumpRouterMap(false)
	mw := NewMiddleware()
	server.BindMiddleware("/*any", mw.CORS, mw.ResponseHandler)
	server.BindHandler("/ping", func(r *ghttp.Request) {
		r.Response.WriteJson(g.Map{"code": 0, "data": "pong"})
	})
	if err := server.Start(); err != nil {
		t.Fatalf("server.Start failed: %v", err)
	}
	t.Cleanup(func() { _ = server.Shutdown() })
	return fmt.Sprintf("http://127.0.0.1:%d", server.GetListenedPort())
}

func doCORSRequest(t *testing.T, base, method, origin string) (http.Header, int) {
	t.Helper()
	req, err := http.NewRequest(method, base+"/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Header, resp.StatusCode
}

func TestCORSMiddlewareDefaultAndWildcardAllowAll(t *testing.T) {
	// 1. 未配置 corsAllowOrigins：保持原有 CORSDefault 行为，任意来源均可跨域
	base := startCORSMiddlewareServer(t, "server:\n  swaggerPath: \"/swagger\"\n")
	headers, status := doCORSRequest(t, base, http.MethodGet, "https://any-site.example.com")
	if status != http.StatusOK || headers.Get("Access-Control-Allow-Origin") != "https://any-site.example.com" {
		t.Fatalf("unconfigured CORS should allow any origin, got status=%d acao=%q", status, headers.Get("Access-Control-Allow-Origin"))
	}

	// 2. 显式配置 ["*"]
	base = startCORSMiddlewareServer(t, "server:\n  corsAllowOrigins: [\"*\"]\n")
	headers, _ = doCORSRequest(t, base, http.MethodGet, "https://other.example.net")
	if acao := headers.Get("Access-Control-Allow-Origin"); acao != "https://other.example.net" && acao != "*" {
		t.Fatalf("corsAllowOrigins [\"*\"] should allow all, got acao=%q", acao)
	}
}

func TestCORSMiddlewareWhitelistRejectsUntrustedOrigin(t *testing.T) {
	// 同时覆盖带协议完整 Origin 写法和纯域名写法
	base := startCORSMiddlewareServer(t, `
server:
  corsAllowOrigins:
    - "https://admin.example.com"
    - "example.org"
`)

	// 白名单精确域名：ACAO 回显对应 Origin
	for _, origin := range []string{"https://admin.example.com", "https://example.org"} {
		headers, status := doCORSRequest(t, base, http.MethodGet, origin)
		if status != http.StatusOK || headers.Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("allowed origin %q expected ACAO=%q, got status=%d acao=%q", origin, origin, status, headers.Get("Access-Control-Allow-Origin"))
		}
	}

	// GoFrame 的 IsSubDomain 会放行主域名下的子域名（如 sub.example.org）：
	// 这里验证实际子域名放行行为与边界（相似后缀域名不得放行）。
	headersSub, _ := doCORSRequest(t, base, http.MethodGet, "https://sub.example.org")
	t.Logf("sub.example.org under example.org whitelist -> ACAO=%q", headersSub.Get("Access-Control-Allow-Origin"))
	if acao := headersSub.Get("Access-Control-Allow-Origin"); acao != "https://sub.example.org" {
		t.Fatalf("expected subdomain sub.example.org to be allowed by IsSubDomain, got acao=%q", acao)
	}

	// 恶意域名：Access-Control-Allow-Origin 不得被设置为恶意 Origin
	evilOrigins := []string{
		"https://evil.com",
		"https://eviladmin.example.com",
		"https://admin.example.com.evil.net",
		"https://notexample.org",
	}
	for _, evil := range evilOrigins {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			headers, _ := doCORSRequest(t, base, method, evil)
			acao := headers.Get("Access-Control-Allow-Origin")
			if acao == evil {
				t.Fatalf("evil origin %q must NOT be reflected in Access-Control-Allow-Origin (%s)", evil, method)
			}
		}
	}
}
