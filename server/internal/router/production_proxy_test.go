package router

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"github.com/gorilla/websocket"

	"hotgo/api/admin/common"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/token"
	"hotgo/internal/logic/middleware"
	"hotgo/internal/model"
	"hotgo/internal/service"
	ws "hotgo/internal/websocket"
)

// proxyTestAuthorization 在测试内由 token.Login 生成真实 JWT，再由下方 middleware 注入身份。
var proxyTestAuthorization string

type proxyTestMiddleware struct{ service.IMiddleware }

func (proxyTestMiddleware) AdminRateLimitIP(r *ghttp.Request) { r.Middleware.Next() }

func (m proxyTestMiddleware) WebSocketAuth(r *ghttp.Request) {
	// 只替换测试会话的数据库身份加载，令牌真实性仍由 PeekLoginUser 校验；没有会话仍走原鉴权。
	if token.GetAuthorization(r) != proxyTestAuthorization || proxyTestAuthorization == "" {
		m.IMiddleware.WebSocketAuth(r)
		return
	}
	user, err := token.PeekLoginUser(r)
	if err != nil {
		m.IMiddleware.WebSocketAuth(r)
		return
	}
	contexts.SetUser(r.Context(), user)
	r.Middleware.Next()
}

func TestProductionRoutesThroughTLSProxy(t *testing.T) {
	const (
		publicPath = "/panel/nested/"
		adminPath  = "/ops/api"
		socketPath = adminPath + "/socket"
		page       = "<!doctype html><title>proxy test</title>"
	)
	adapter, err := gcfg.NewAdapterContent(fmt.Sprintf(`
cache:
  adapter: memory
system:
  isCluster: false
router:
  admin:
    prefix: %q
    publicPath: %q
  websocket:
    prefix: %q
    sameOrigin: true
    exceptLogin: []
jaeger:
  switch: false
`, adminPath, publicPath, socketPath))
	if err != nil {
		t.Fatal(err)
	}
	cfg := g.Cfg()
	oldAdapter, oldMiddleware := cfg.GetAdapter(), service.Middleware()
	oldToken := token.GetConfig()
	cfg.SetAdapter(adapter)
	// 内存缓存 + 真实 token：WS 侧按令牌校验，测试不依赖 DB/Redis。
	if err := cache.SetAdapter(context.Background()); err != nil {
		t.Fatal(err)
	}
	token.SetConfig(&model.TokenConfig{
		SecretKey: "router-ws-test-key", Expires: 3600,
		AutoRefresh: false, MaxRefreshTimes: 0, RefreshInterval: 1,
		MultiLogin: true,
	})
	user := &model.Identity{Id: 1, App: consts.AppAdmin}
	proxyTestAuthorization, _, err = token.Login(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	mw := proxyTestMiddleware{middleware.NewMiddleware()}
	service.RegisterMiddleware(mw)
	t.Cleanup(func() {
		cfg.SetAdapter(oldAdapter)
		token.SetConfig(oldToken)
		service.RegisterMiddleware(oldMiddleware)
	})

	root := t.TempDir()
	assets := filepath.Join(root, "panel", "nested")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "index.html"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	server := g.Server(fmt.Sprintf("%s_%d", t.Name(), time.Now().UnixNano()))
	server.SetAddr("127.0.0.1:0")
	server.SetDumpRouterMap(false)
	server.SetServerRoot(root)
	server.SetIndexFiles([]string{"index.html"})
	server.BindMiddleware("/*any", mw.Ctx, mw.ResponseHandler)
	ctx := context.Background()
	server.Group("/", func(group *ghttp.RouterGroup) {
		Admin(ctx, group)
		WebSocket(ctx, group)
	})
	t.Cleanup(ws.Stop)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown() })

	upstream := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", server.GetListenedPort())}
	// 单个代理入口保留路径和查询参数，只在外部提供 TLS。
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(upstream))
	t.Cleanup(proxy.Close)
	client := proxy.Client()
	client.Timeout = 5 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(path string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, proxy.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("hostname", "127.0.0.1")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		return res
	}
	if res := get("/login"); res.StatusCode != http.StatusFound || res.Header.Get("Location") != publicPath {
		t.Fatalf("/login: status=%d, location=%q", res.StatusCode, res.Header.Get("Location"))
	}
	res := get(publicPath)
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || string(body) != page {
		t.Fatalf("front end: status=%d, body=%q, error=%v", res.StatusCode, body, err)
	}
	var siteConfig struct {
		Data common.SiteConfigRes `json:"data"`
	}
	res = get(adminPath + "/site/config")
	if err := json.NewDecoder(res.Body).Decode(&siteConfig); err != nil || res.StatusCode != http.StatusOK || siteConfig.Data.WsAddr != socketPath {
		t.Fatalf("site config: status=%d, wsAddr=%q, error=%v", res.StatusCode, siteConfig.Data.WsAddr, err)
	}

	endpoint, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Scheme, endpoint.Path = "wss", siteConfig.Data.WsAddr
	dialer := websocket.Dialer{
		TLSClientConfig:  client.Transport.(*http.Transport).TLSClientConfig,
		HandshakeTimeout: 5 * time.Second,
	}
	if conn, denied, err := dialer.Dial(endpoint.String(), nil); err == nil {
		_ = conn.Close()
		t.Fatal("an unauthenticated connection upgraded")
	} else if denied == nil {
		t.Fatalf("expected an HTTP authentication response, got %v", err)
	} else {
		_ = denied.Body.Close()
	}

	dialer.Subprotocols = []string{token.WebSocketProtocol, token.WebSocketAuthPrefix + proxyTestAuthorization}
	conn, upgrade, err := dialer.Dial(endpoint.String(), nil)
	if err != nil {
		if upgrade != nil {
			_ = upgrade.Body.Close()
			t.Fatalf("WebSocket upgrade: status=%d, error=%v", upgrade.StatusCode, err)
		}
		t.Fatal(err)
	}
	defer conn.Close()
	if upgrade.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket upgrade: status=%d", upgrade.StatusCode)
	}
	if conn.Subprotocol() != token.WebSocketProtocol {
		t.Fatalf("unexpected or credential-bearing selected subprotocol: %q", conn.Subprotocol())
	}
	deadline := time.Now().Add(5 * time.Second)
	_ = conn.SetWriteDeadline(deadline)
	_ = conn.SetReadDeadline(deadline)
	if err := conn.WriteJSON(ws.WRequest{Event: "ping"}); err != nil {
		t.Fatal(err)
	}
	var reply ws.WResponse
	if err := conn.ReadJSON(&reply); err != nil || reply.Event != "ping" {
		t.Fatalf("WebSocket heartbeat: event=%q, error=%v", reply.Event, err)
	}
}
