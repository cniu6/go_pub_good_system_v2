package common

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/net/goai"

	"hotgo/internal/consts"
	"hotgo/internal/library/captcha"
	"hotgo/internal/service"
	"hotgo/utility/simple"
)

const (
	swaggerAuthCookie = "hg_doc_auth"
)

// 验证码函数独立为包内变量，便于测试替换校验逻辑
var (
	swaggerCaptchaGenerate = captcha.Generate
	swaggerCaptchaVerify   = captcha.Verify

	swaggerGeneratedPassOnce sync.Once
	swaggerGeneratedPass     string
)

// swaggerPassword 读取接口文档访问密码：
//   - 显式配置空字符串 "" 表示关闭密码保护；
//   - 未配置该项时不回退到公开默认弱口令，而是生成随机强密码并打印一次到日志；
//   - 若密码仍是旧默认弱口令 "hotgo"，打 Warning 提醒尽快修改。
func swaggerPassword(ctx context.Context) string {
	if v, err := g.Cfg().Get(ctx, "server.swaggerPassword"); err == nil && !v.IsNil() {
		pwd := v.String()
		if pwd == "hotgo" {
			g.Log().Warning(ctx, "接口文档仍在使用默认访问密码 hotgo，生产环境请立即修改 server.swaggerPassword")
		}
		return pwd
	}
	swaggerGeneratedPassOnce.Do(func() {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			b = []byte(fmt.Sprintf("%d", time.Now().UnixNano()))
		}
		swaggerGeneratedPass = hex.EncodeToString(b)
		g.Log().Warningf(ctx, "未配置 server.swaggerPassword，已生成临时随机文档访问密码（重启失效）：%s；如需关闭密码保护请显式设为 \"\" 空字符串", swaggerGeneratedPass)
	})
	return swaggerGeneratedPass
}

type sCommonSwagger struct{}

func NewCommonSwagger() *sCommonSwagger {
	return &sCommonSwagger{}
}

func init() {
	service.RegisterCommon(NewCommonSwagger())
}

// BindSwaggerDoc 给接口文档加上访问密码，并切换为便于搜索和调试的文档界面
func (s *sCommonSwagger) BindSwaggerDoc(ctx context.Context, server *ghttp.Server) {
	swaggerPath := swaggerDocPath(ctx)
	openApiPath := openApiDocPath(ctx)

	if swaggerPath != "" {
		server.BindHookHandler(swaggerPath, ghttp.HookBeforeServe, s.serveSwaggerDoc)
		server.BindHookHandler(swaggerPath+"/*", ghttp.HookBeforeServe, s.serveSwaggerDoc)
	}
	if openApiPath != "" && openApiPath != swaggerPath {
		server.BindHookHandler(openApiPath, ghttp.HookBeforeServe, s.serveSwaggerDoc)
	}
}

func swaggerDocPath(ctx context.Context) string {
	path := strings.TrimRight(g.Cfg().MustGet(ctx, "server.swaggerPath", "/swagger").String(), "/")
	if path == "" {
		return "/swagger"
	}
	return path
}

func openApiDocPath(ctx context.Context) string {
	return g.Cfg().MustGet(ctx, "server.openapiPath", "/api.json").String()
}

func swaggerScriptPath(ctx context.Context) string {
	return swaggerDocPath(ctx) + "/rapidoc-min.js"
}

func (s *sCommonSwagger) checkAuthCookie(r *ghttp.Request) bool {
	expect := swaggerPasswordHash(swaggerPassword(r.Context()))
	return subtle.ConstantTimeCompare([]byte(r.Cookie.Get(swaggerAuthCookie, "").String()), []byte(expect)) == 1
}

func swaggerPasswordHash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

func swaggerRequestIsHTTPS(r *ghttp.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.GetHeader("X-Forwarded-Proto"), "https")
}

// serveSwaggerDoc 校验文档密码，通过后输出文档或受保护的文档脚本
func (s *sCommonSwagger) serveSwaggerDoc(r *ghttp.Request) {
	ctx := r.Context()
	openApiPath := openApiDocPath(ctx)
	scriptPath := swaggerScriptPath(ctx)
	password := swaggerPassword(ctx)

	// RapiDoc 脚本本身也受密码保护，且必须在通用路径分支之前精确匹配
	if r.URL.Path == scriptPath && password != "" {
		if !s.checkAuthCookie(r) {
			r.Response.Header().Set("Content-Type", "text/plain; charset=utf-8")
			r.Response.WriteStatus(http.StatusUnauthorized, http.StatusText(http.StatusUnauthorized))
			r.ExitAll()
			return
		}
		s.writeSwaggerScript(r)
		return
	}

	if password == "" || s.checkAuthCookie(r) {
		s.serveSwaggerAuthed(r)
		return
	}

	tip := ""
	if r.Method == http.MethodPost {
		if !swaggerCaptchaVerify(r.GetForm("cid", "").String(), r.GetForm("code", "").String()) {
			tip = `<p class="err">验证码错误</p>`
		} else {
			got := swaggerPasswordHash(r.GetForm("access", "").String())
			expect := swaggerPasswordHash(password)
			if subtle.ConstantTimeCompare([]byte(got), []byte(expect)) == 1 {
				r.Cookie.SetHttpCookie(&http.Cookie{
					Name:     swaggerAuthCookie,
					Value:    expect,
					Path:     "/",
					MaxAge:   30 * 24 * 3600,
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
					Secure:   swaggerRequestIsHTTPS(r),
				})
				r.Response.Header().Set("Location", r.URL.Path)
				r.Response.WriteHeader(http.StatusFound)
				r.ExitAll()
				return
			}
			tip = `<p class="err">密码不正确</p>`
		}
	}

	// 未认证的 OpenAPI 请求、未认证文档脚本一律不返回登录页 HTML，避免调用方误解析
	if r.URL.Path == openApiPath {
		r.Response.Header().Set("Content-Type", "text/plain; charset=utf-8")
		r.Response.WriteStatus(http.StatusUnauthorized, "Unauthorized")
		r.ExitAll()
		return
	}

	s.writeSwaggerPasswordPage(r, tip)
}

// writeSwaggerPasswordPage 输出文档访问密码页，并带上图形验证码
func (s *sCommonSwagger) writeSwaggerPasswordPage(r *ghttp.Request, tip string) {
	// 文档密码页是纯 HTML form，不能依赖后台的极验等 JS 验证码组件，固定使用图形字符验证码
	cid, base64 := swaggerCaptchaGenerate(r.Context(), consts.CaptchaTypeString)
	r.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
	r.Response.Header().Set("Cache-Control", "no-store")
	r.Response.Write(fmt.Sprintf(swaggerPasswordPage, html.EscapeString(cid), html.EscapeString(base64), tip))
	r.ExitAll()
}

// serveSwaggerAuthed 密码校验通过后输出文档页面、OpenAPI 内容或脚本
func (s *sCommonSwagger) serveSwaggerAuthed(r *ghttp.Request) {
	openApiPath := openApiDocPath(r.Context())
	swaggerPath := swaggerDocPath(r.Context())
	if r.URL.Path == swaggerScriptPath(r.Context()) {
		s.writeSwaggerScript(r)
		return
	}
	if openApiPath != "" && r.URL.Path == openApiPath {
		s.writeSwaggerSpec(r)
		return
	}
	if swaggerPath != "" && (r.URL.Path == swaggerPath || r.URL.Path == swaggerPath+"/") {
		s.writeSwaggerUI(r)
		return
	}
	r.Response.WriteStatus(http.StatusNotFound)
	r.ExitAll()
}

// writeSwaggerScript 读取并输出 RapiDoc 脚本，不依赖 publicPath 或静态目录映射
func (s *sCommonSwagger) writeSwaggerScript(r *ghttp.Request) {
	ctx := r.Context()
	serverRoot := g.Cfg().MustGet(ctx, "server.serverRoot", "config/public").String()
	candidates := []string{
		filepath.Join(serverRoot, "resource", "js", "rapidoc-min.js"),
		filepath.Join("config", "public", "resource", "js", "rapidoc-min.js"),
	}
	for _, file := range candidates {
		if file == "" {
			continue
		}
		data, err := os.ReadFile(file)
		if err == nil {
			r.Response.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			r.Response.Header().Set("Cache-Control", "private, max-age=3600")
			r.Response.Write(data)
			r.ExitAll()
			return
		}
	}
	r.Response.WriteStatus(http.StatusNotFound)
	r.ExitAll()
}

// writeSwaggerUI 输出接口文档页面
func (s *sCommonSwagger) writeSwaggerUI(r *ghttp.Request) {
	ctx := r.Context()
	adminPrefix := strings.TrimRight(simple.RouterPrefix(ctx, consts.AppAdmin), "/")
	openApiPath := openApiDocPath(ctx)
	loginPath := adminPrefix + "/site/accountLogin"
	infoPath := adminPrefix + "/member/info"
	page := strings.NewReplacer(
		"{SwaggerUIDocUrl}", openApiPath,
		"{RapiDocScriptUrl}", swaggerScriptPath(ctx),
		"{LoginPath}", loginPath,
		"{InfoPath}", infoPath,
		"{LoginHash}", swaggerMethodSlug("post", loginPath),
		"{InfoHash}", swaggerMethodSlug("get", infoPath),
	).Replace(swaggerUITemplate)
	r.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
	r.Response.Header().Set("Cache-Control", "no-store")
	r.Response.Write(page)
	r.ExitAll()
}

// writeSwaggerSpec 输出文档，并去掉首页、同时支持 GET/POST 时的 GET，以及与根路径重复的 /home 路径。
// 只修改值副本，绝不改动 server.GetOpenApi() 共享对象，避免并发请求与重复请求数据污染。
func (s *sCommonSwagger) writeSwaggerSpec(r *ghttp.Request) {
	oai := r.Server.GetOpenApi()
	if oai == nil {
		r.Response.WriteStatus(http.StatusNotFound)
		r.ExitAll()
		return
	}
	homePrefix := strings.TrimRight(simple.RouterPrefix(r.Context(), consts.AppHome), "/")
	paths := make(goai.Paths, len(oai.Paths))
	for path, item := range oai.Paths {
		if path == "/" {
			continue
		}
		if homePrefix != "" && homePrefix != "/" {
			bare := ""
			if path == homePrefix {
				bare = "/"
			} else if strings.HasPrefix(path, homePrefix+"/") {
				bare = path[len(homePrefix):]
			}
			if bare != "" {
				if _, ok := oai.Paths[bare]; ok {
					continue
				}
			}
		}
		copied := item
		if copied.Get != nil && copied.Post != nil {
			copied.Get = nil
		}
		paths[path] = copied
	}
	n := 0
	for _, p := range paths {
		ops := []*goai.Operation{p.Connect, p.Delete, p.Get, p.Head, p.Options, p.Patch, p.Post, p.Put, p.Trace}
		for _, op := range ops {
			if op != nil {
				n++
			}
		}
	}
	doc := *oai
	doc.Paths = paths
	doc.Info = goai.Info{
		Title:   "HotGo 接口文档",
		Version: consts.VersionApp,
		Description: fmt.Sprintf("系统版本：%s\n\n收录接口：%d 个\n\n当前时间：%s",
			consts.VersionApp, n, time.Now().Format("2006-01-02 15:04:05")),
	}
	r.Response.Header().Set("Cache-Control", "no-store")
	r.Response.WriteJson(doc)
	r.ExitAll()
}

// swaggerMethodSlug 按 RapiDoc 的规则生成接口锚点
func swaggerMethodSlug(method, path string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range path {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.ToLower(method) + "-" + strings.Trim(b.String(), "-")
}

const swaggerPasswordPage = `<!DOCTYPE html>
<html lang="zh-cmn-Hans">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>HotGo 接口文档</title>
<style>
html, body { height: 100%%; margin: 0; }
body { font-family: Helvetica Neue, Helvetica, PingFang SC, Hiragino Sans GB, Microsoft YaHei, "\5FAE\8F6F\96C5\9ED1", Arial, sans-serif; line-height: 1.5; color: #515a6e; font-size: 14px; background-color: #f7f7f7; }
.view-account { display: flex; flex-direction: column; height: 100vh; overflow: auto; }
.view-account-container { flex: 1; padding: 62px 12px; max-width: 484px; min-width: 320px; margin: 0 auto; }
.card { background: #fff; padding: 24px; }
.header { display: flex; align-items: center; justify-content: center; }
.title { font-size: 26px; color: #2d8cf0; }
form { padding-top: 24px; }
input { width: 100%%; box-sizing: border-box; height: 40px; padding: 0 12px; border: 1px solid #e0e0e6; border-radius: 3px; font-size: 14px; color: #515a6e; outline: none; }
input:focus { border-color: #2d8cf0; }
.captcha { display: flex; margin-top: 16px; }
.captcha input { flex: 1; }
.captcha img { width: 100px; height: 40px; margin-left: 8px; cursor: pointer; border: 1px solid #e0e0e6; border-radius: 3px; }
button { margin-top: 24px; width: 100%%; height: 40px; border: 0; border-radius: 3px; background: #2d8cf0; color: #fff; font-size: 14px; cursor: pointer; }
button:hover { background: #57a3f3; }
.err { margin: 12px 0 0; color: #d03050; font-size: 13px; }
</style>
</head>
<body>
<div class="view-account">
  <div class="view-account-container">
    <div class="card">
      <div class="header">
        <span class="title">HotGo 接口文档</span>
      </div>
      <form method="post" autocomplete="off">
        <input type="password" name="access" placeholder="访问密码" autofocus autocomplete="off"/>
        <div class="captcha">
          <input type="text" name="code" placeholder="验证码" autocomplete="off"/>
          <input type="hidden" name="cid" value="%s"/>
          <img src="%s" alt="点击刷新" title="点击刷新验证码" onclick="location.reload()"/>
        </div>
        <button type="submit">进入</button>
        %s
      </form>
    </div>
  </div>
</div>
</body>
</html>`

const swaggerUITemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<title>HotGo 接口文档</title>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
body { margin: 0; padding: 0; }
rapi-doc { width: 100%; height: 100vh; }
.auth-guide { margin: 4px 0 8px; color: #1f2329; font-size: 14px; line-height: 1.75; max-width: 760px; }
.auth-guide p { margin: 0 0 8px; }
.auth-guide ol { margin: 0; padding-left: 20px; }
.auth-guide li { margin: 0 0 8px; }
.auth-guide code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 13px; background: #f4f6f8; padding: 1px 4px; border-radius: 4px; }
.auth-guide a { color: #2d8cf0; text-decoration: none; }
</style>
<script type="module" src="{RapiDocScriptUrl}"></script>
</head>
<body>
<rapi-doc
	render-style="focused"
	theme="light"
	primary-color="#2d8cf0"
	heading-text="HotGo 接口文档"
	schema-style="tree"
	schema-expand-level="1"
	show-components="false"
	show-method-in-nav-bar="as-colored-block"
	nav-item-spacing="compact"
	allow-search="true"
	allow-advanced-search="true"
	allow-try="true"
	show-curl-before-try="true"
	allow-authentication="true"
	persist-auth="true"
	allow-server-selection="true"
	allow-spec-url-load="false"
	allow-spec-file-load="false"
	allow-spec-file-download="true"
	fill-request-fields-with-example="true"
>
	<div slot="auth" class="auth-guide">
		<p>大部分后台接口要先登录拿到 JWT 令牌，再放到请求头里使用。登录接口本身不用带令牌。</p>
		<p>请求头：<code>Authorization: Bearer {token}</code></p>
		<ol>
			<li>打开 <a href="#{LoginHash}">账号登录</a> <code>POST {LoginPath}</code>，提交用户名和密码。响应里的 <code>data.token</code> 就是 JWT 令牌。</li>
			<li>之后访问后台接口时，请求头带上 <code>Authorization: Bearer {token}</code>。</li>
			<li>打开 <a href="#{InfoHash}">获取登录用户信息</a> <code>GET {InfoPath}</code>，可以拿到当前登录人的 <code>username</code>、<code>realName</code>、<code>avatar</code>、<code>mobile</code>、<code>balance</code> 等信息。</li>
		</ol>
	</div>
</rapi-doc>
<script>
(function () {
	var textMap = {
		"Filter": "筛选",
		"SEARCH": "搜索",
		"Search": "搜索",
		"CLEAR": "清除",
		"API Servers": "接口服务",
		"API Server": "接口服务",
		"Authentication": "鉴权",
		"Authorization": "鉴权",
		"OPERATIONS": "接口列表",
		"COMPONENTS": "模型",
		"Server variables": "服务变量",
		"Request": "请求",
		"Response": "响应",
		"Callback request": "回调请求",
		"Request Body": "请求体",
		"Authorization Header": "请求头",
		"EXAMPLE": "示例",
		"SCHEMA": "结构",
		"FILL EXAMPLE": "填入示例",
		"TRY": "调试",
		"TRYING...": "请求中...",
		"CLEAR RESPONSE": "清空响应",
		"API Path": "接口路径",
		"API Description": "接口说明",
		"API Parameters": "接口参数",
		"Request Body Parameters": "请求体参数",
		"Response Description": "响应说明",
		"No API key applied": "尚未填入 JWT 令牌",
		"Key Applied": "已填写",
		"Required scopes:": "所需权限：",
		"Download OpenAPI spec": "下载接口文档",
		"View OpenAPI spec (New Tab)": "新窗口查看文档",
		"Expand all": "全部展开",
		"Collapse all": "全部收起"
	};
	var placeholderMap = {
		"Filter": "筛选接口",
		"search text...": "搜索内容",
		"Spec URL": "文档地址",
		"api-token": "密钥",
		"username": "用户名",
		"password": "密码"
	};
	var seen = new WeakSet();
	var scheduled = false;
	var rootEl = null;
	function translateNode(node) {
		var raw = node.nodeValue;
		if (!raw) return;
		var text = raw.trim();
		if (textMap[text]) {
			node.nodeValue = raw.replace(text, textMap[text]);
			return;
		}
		if (text.indexOf("SELECTED:") === 0) {
			node.nodeValue = "当前：" + text.slice(9).replace(/^\s*none\s*$/, "无");
			return;
		}
		if (text.indexOf("Response Status:") === 0) {
			node.nodeValue = "响应状态：" + text.slice(16);
		}
	}
	function walk(root) {
		if (!root) return;
		var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
		var node;
		while ((node = walker.nextNode())) translateNode(node);
		var nodes = root.querySelectorAll("*");
		for (var i = 0; i < nodes.length; i++) {
			var el = nodes[i];
			if (el.placeholder && placeholderMap[el.placeholder]) el.placeholder = placeholderMap[el.placeholder];
			if (el.title && textMap[el.title]) el.title = textMap[el.title];
			if (el.shadowRoot) {
				watch(el.shadowRoot);
				walk(el.shadowRoot);
			}
		}
	}
	function schedule() {
		if (scheduled || !rootEl || !rootEl.shadowRoot) return;
		scheduled = true;
		requestAnimationFrame(function () {
			scheduled = false;
			walk(rootEl.shadowRoot);
		});
	}
	function watch(root) {
		if (!root || seen.has(root)) return;
		seen.add(root);
		new MutationObserver(schedule).observe(root, { childList: true, subtree: true, characterData: true });
	}
	function boot() {
		rootEl = document.querySelector("rapi-doc");
		if (!rootEl || !rootEl.shadowRoot) {
			setTimeout(boot, 50);
			return;
		}
		if (!rootEl.getAttribute("spec-url")) {
			rootEl.setAttribute("spec-url", "{SwaggerUIDocUrl}");
		}
		if (!rootEl.shadowRoot.getElementById("auth-guide-style")) {
			var style = document.createElement("style");
			style.id = "auth-guide-style";
			style.textContent = "#auth .auth-status{display:none}";
			rootEl.shadowRoot.appendChild(style);
		}
		watch(rootEl.shadowRoot);
		schedule();
	}
	boot();
})();
</script>
</body>
</html>`
