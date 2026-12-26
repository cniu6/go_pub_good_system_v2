package common

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/net/goai"
	"github.com/gogf/gf/v2/os/gcfg"

	"hotgo/internal/logic/middleware"
)

func setSwaggerTestConfig(t *testing.T, content string) {
	t.Helper()
	adapter, err := gcfg.NewAdapterContent(content)
	if err != nil {
		t.Fatalf("NewAdapterContent failed: %v", err)
	}
	cfg := g.Cfg()
	original := cfg.GetAdapter()
	cfg.SetAdapter(adapter)
	t.Cleanup(func() { cfg.SetAdapter(original) })
}

type swaggerTestEnv struct {
	server *ghttp.Server
	base   string
	client *http.Client
}

func startSwaggerTestServer(t *testing.T, swaggerPath, openApiPath string) *swaggerTestEnv {
	return startSwaggerTestServerWithPassword(t, swaggerPath, openApiPath, "hotgo")
}

func startSwaggerTestServerWithPassword(t *testing.T, swaggerPath, openApiPath, password string) *swaggerTestEnv {
	t.Helper()
	// 测试二进制工作目录是 server/internal/logic/common，把 serverRoot 指到仓库真实静态目录，确保脚本读取分支被真实覆盖
	realStaticRoot := filepath.Join("..", "..", "..", "config", "public")
	if _, err := os.Stat(filepath.Join(realStaticRoot, "resource", "js", "rapidoc-min.js")); err != nil {
		t.Fatalf("rapidoc-min.js not found at %s: %v", realStaticRoot, err)
	}
	absRoot, err := filepath.Abs(realStaticRoot)
	if err != nil {
		t.Fatal(err)
	}
	setSwaggerTestConfig(t, fmt.Sprintf(`
system:
  debug: false
server:
  swaggerPath: %q
  openapiPath: %q
  swaggerPassword: %q
  serverRoot: %q
router:
  admin:
    prefix: "/hidden-admin"
  home:
    prefix: "/home"
`, swaggerPath, openApiPath, password, filepath.ToSlash(absRoot)))
	ctx := context.Background()

	server := g.Server(fmt.Sprintf("swagger-test-%d", time.Now().UnixNano()))
	server.SetAddr("127.0.0.1:0")
	server.SetDumpRouterMap(false)
	// 与 cmd/http.go 一致：先绑定 Swagger Hook，再绑定全局 BeforeServe Hook 和中间件（含 CORS、ResponseHandler）
	svcCommon := NewCommonSwagger()
	svcCommon.BindSwaggerDoc(ctx, server)
	mw := middleware.NewMiddleware()
	server.BindMiddleware("/*any", mw.CORS, mw.ResponseHandler)
	server.BindHandler("/hidden-admin/site/accountLogin", func(r *ghttp.Request) {
		r.Response.WriteJson(g.Map{"code": 0})
	})

	// 构造同时含 GET/POST 的路径、/home 重复路径，验证过滤与指针污染保护
	oai := server.GetOpenApi()
	oai.Paths = goai.Paths{
		"/":                      {Get: &goai.Operation{Summary: "root-get"}},
		"/ops":                   {Get: &goai.Operation{Summary: "ops-get"}, Post: &goai.Operation{Summary: "ops-post"}},
		"/home/hello":            {Get: &goai.Operation{Summary: "home-get"}},
		"/hello":                 {Get: &goai.Operation{Summary: "hello-get"}},
		"/hidden-admin/only-get": {Get: &goai.Operation{Summary: "only-get"}},
	}

	if err := server.Start(); err != nil {
		t.Fatalf("server.Start failed: %v", err)
	}
	t.Cleanup(func() { _ = server.Shutdown() })

	return &swaggerTestEnv{
		server: server,
		base:   fmt.Sprintf("http://127.0.0.1:%d", server.GetListenedPort()),
		client: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (e *swaggerTestEnv) get(t *testing.T, path string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("GET %s failed: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func (e *swaggerTestEnv) postForm(t *testing.T, path string, values url.Values, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.base+path, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("POST %s failed: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestSwaggerDocProtectedWithPasswordAndCaptcha(t *testing.T) {
	env := startSwaggerTestServer(t, "/admin/swagger", "/admin/api.json")

	// 1. 未登录 GET 文档页：返回 200 纯 HTML（含密码框和验证码 cid），不被 ResponseHandler 包成 JSON
	resp, body := env.get(t, "/admin/swagger")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/swagger status = %d, want 200; body=%s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("GET /admin/swagger Content-Type = %q, want text/html; body=%s", ct, body)
	}
	if strings.Contains(body, `"traceID"`) || strings.Contains(body, `"message":"操作成功"`) {
		t.Fatalf("HTML response was wrapped by ResponseHandler: %s", body)
	}
	if !strings.Contains(body, `name="access"`) || !strings.Contains(body, `name="cid"`) {
		t.Fatalf("password page missing access/cid fields: %s", body)
	}
	cidRe := regexp.MustCompile(`name="cid" value="([^"]+)"`)
	matches := cidRe.FindStringSubmatch(body)
	if len(matches) < 2 || matches[1] == "" {
		t.Fatalf("cannot extract cid from password page")
	}

	// 2. 未登录 GET OpenAPI JSON：返回 401 纯文本 Unauthorized，不返回登录页也不泄露接口定义
	resp, body = env.get(t, "/admin/api.json")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /admin/api.json status = %d, want 401; body=%s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "application/json") {
		t.Fatalf("401 Content-Type should not be json: %q", ct)
	}

	// 未认证请求 RapiDoc 脚本：返回 401，不泄露脚本也不返回 HTML 登录页
	resp, _ = env.get(t, "/admin/swagger/rapidoc-min.js")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated script status = %d, want 401", resp.StatusCode)
	}

	// 3. POST 错误密码（验证码通过）→ 回到登录页并提示“密码不正确”
	origVerify := swaggerCaptchaVerify
	swaggerCaptchaVerify = func(cid, code string) bool { return cid != "" }
	defer func() { swaggerCaptchaVerify = origVerify }()

	resp, body = env.postForm(t, "/admin/swagger", url.Values{
		"cid":    {matches[1]},
		"code":   {"1234"},
		"access": {"wrong-password"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "密码不正确") {
		t.Fatalf("wrong password POST expected password error page, status=%d body=%s", resp.StatusCode, body)
	}
	if len(resp.Cookies()) > 0 {
		for _, c := range resp.Cookies() {
			if c.Name == swaggerAuthCookie {
				t.Fatalf("wrong password must not set auth cookie")
			}
		}
	}

	// 验证码错误分支
	swaggerCaptchaVerify = func(cid, code string) bool { return false }
	_, body = env.postForm(t, "/admin/swagger", url.Values{"cid": {matches[1]}, "code": {"bad"}, "access": {"hotgo"}})
	if !strings.Contains(body, "验证码错误") {
		t.Fatalf("bad captcha expected 验证码错误 tip, got: %s", body)
	}

	// 4. 正确密码 POST → 设置认证 Cookie 并 302 跳回文档页；携带 Cookie 后访问 HTML、脚本、OpenAPI JSON
	swaggerCaptchaVerify = func(cid, code string) bool { return cid == "cid-ok" }
	resp, _ = env.postForm(t, "/admin/swagger", url.Values{
		"cid":    {"cid-ok"},
		"code":   {"ok"},
		"access": {"hotgo"},
	})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/swagger" {
		t.Fatalf("correct password expected 302 to /admin/swagger, got status=%d location=%s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var authCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == swaggerAuthCookie {
			authCookie = c
		}
	}
	if authCookie == nil {
		t.Fatal("expected hg_doc_auth cookie after correct password")
	}
	sum := sha256.Sum256([]byte("hotgo"))
	if authCookie.Value != hex.EncodeToString(sum[:]) {
		t.Fatalf("cookie value mismatch: %s", authCookie.Value)
	}
	if !authCookie.HttpOnly || authCookie.Path != "/" || authCookie.Secure {
		t.Fatalf("unexpected cookie attributes: %+v", authCookie)
	}

	// 携带 Cookie 请求文档 HTML：必须是 RapiDoc 纯 HTML，引用受保护脚本路径，不被包成 JSON
	resp, body = env.get(t, "/admin/swagger", authCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("authed GET /admin/swagger status=%d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, "<rapi-doc") || !strings.Contains(body, `src="/admin/swagger/rapidoc-min.js"`) {
		t.Fatalf("RapiDoc HTML missing rapi-doc tag or script path: %s", body)
	}
	if !strings.Contains(body, `setAttribute("spec-url", "/admin/api.json")`) {
		t.Fatalf("RapiDoc HTML did not inject custom openapiPath: %s", body)
	}
	if strings.Contains(body, `"code":0`) || strings.Contains(body, "name=\"access\"") {
		t.Fatalf("authed swagger HTML invalid: %s", body)
	}

	// 携带 Cookie 请求脚本：返回 JS Content-Type 与 Cache-Control
	resp, body = env.get(t, "/admin/swagger/rapidoc-min.js", authCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "application/javascript") {
		t.Fatalf("authed script status=%d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Cache-Control") != "private, max-age=3600" {
		t.Fatalf("unexpected script Cache-Control: %s", resp.Header.Get("Cache-Control"))
	}
	if len(body) < 100000 {
		t.Fatalf("rapidoc script content too short (%d bytes), not loaded from disk?", len(body))
	}

	// 携带 Cookie 请求 OpenAPI JSON：返回纯 OpenAPI JSON（有 paths/openapi 字段，无 code/message 二次包装），且过滤正确
	resp, body = env.get(t, "/admin/api.json", authCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("authed api.json status=%d ct=%s body=%s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var spec struct {
		OpenAPI string                    `json:"openapi"`
		Info    map[string]any            `json:"info"`
		Paths   map[string]map[string]any `json:"paths"`
		Code    *int                      `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &spec); err != nil {
		t.Fatalf("api.json not valid JSON: %v body=%s", err, body)
	}
	if spec.OpenAPI == "" || spec.Paths == nil || spec.Code != nil {
		t.Fatalf("api.json was wrapped or invalid: %s", body)
	}
	if _, ok := spec.Paths["/"]; ok {
		t.Fatalf("root path / should be filtered out")
	}
	if _, ok := spec.Paths["/home/hello"]; ok {
		t.Fatalf("duplicate /home/hello path should be filtered out when /hello exists")
	}
	if _, ok := spec.Paths["/ops"]["get"]; ok {
		t.Fatalf("GET on /ops should be removed when POST also exists")
	}
	if _, ok := spec.Paths["/ops"]["post"]; !ok {
		t.Fatalf("POST on /ops should be preserved")
	}

	// 5. 连续两次生成文档后，原 GetOpenApi().Paths 共享对象未被污染（GET 仍在）
	_, _ = env.get(t, "/admin/api.json", authCookie)
	origOps, exists := env.server.GetOpenApi().Paths["/ops"]
	if !exists || origOps.Get == nil || origOps.Post == nil {
		t.Fatalf("server.GetOpenApi().Paths['/ops'] was mutated! Get=%v Post=%v", origOps.Get, origOps.Post)
	}
	if _, rootExists := env.server.GetOpenApi().Paths["/"]; !rootExists {
		t.Fatal("server.GetOpenApi().Paths['/'] must still exist in shared object")
	}
}

func TestSwaggerDocConcurrentSpecRequestsDoNotRace(t *testing.T) {
	env := startSwaggerTestServerWithPassword(t, "/docs", "/openapi.json", "")

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				req, err := http.NewRequest(http.MethodGet, env.base+"/openapi.json", nil)
				if err != nil {
					t.Errorf("new request: %v", err)
					return
				}
				req.Header.Set("Connection", "close")
				resp, err := env.client.Do(req)
				if err != nil {
					t.Errorf("GET /openapi.json: %v", err)
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("GET /openapi.json status = %d", resp.StatusCode)
					return
				}
			}
		}()
	}
	wg.Wait()
	if origOps := env.server.GetOpenApi().Paths["/ops"]; origOps.Get == nil || origOps.Post == nil {
		t.Fatal("concurrent spec generation mutated shared OpenApi Paths")
	}
}

func TestSwaggerPasswordDisabledAllowsDirectAccess(t *testing.T) {
	env := startSwaggerTestServerWithPassword(t, "/docs", "/docs-openapi.json", "")
	resp, body := env.get(t, "/docs")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "<rapi-doc") {
		t.Fatalf("password disabled should allow direct swagger access, status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = env.get(t, "/docs-openapi.json")
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("password disabled should allow direct api.json access, status=%d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	// 无密码保护时脚本也直接返回 JS
	resp, _ = env.get(t, "/docs/rapidoc-min.js")
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "application/javascript") {
		t.Fatalf("password disabled script status=%d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestSwaggerUnsetPasswordFallsBackToRandomStrongPassword(t *testing.T) {
	swaggerGeneratedPassOnce = sync.Once{}
	swaggerGeneratedPass = ""
	t.Cleanup(func() {
		swaggerGeneratedPassOnce = sync.Once{}
		swaggerGeneratedPass = ""
	})

	// 未配置 swaggerPassword 时不应回退到公开弱口令 hotgo
	setSwaggerTestConfig(t, "server:\n  swaggerPath: \"/docs\"\n")
	p1 := swaggerPassword(context.Background())
	if p1 == "" || p1 == "hotgo" || len(p1) < 16 {
		t.Fatalf("未配置 swaggerPassword 时应返回强随机密码，实际得到 %q", p1)
	}
	if pAgain := swaggerPassword(context.Background()); pAgain != p1 {
		t.Fatalf("同一进程内随机临时密码应保持稳定，第一次 %q 第二次 %q", p1, pAgain)
	}

	// 显式设为空字符串时返回空（关闭保护语义不变）
	setSwaggerTestConfig(t, "server:\n  swaggerPassword: \"\"\n")
	if p2 := swaggerPassword(context.Background()); p2 != "" {
		t.Fatalf("显式配置空串应表示关闭密码保护，实际得到 %q", p2)
	}
}
