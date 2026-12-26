package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReadProductionEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env.production")
	content := "# env\nexport VITE_PUBLIC_PATH='/ops/'\nVITE_GLOB_API_URL_PREFIX=\"/ops/api\" # prefix\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := readProductionEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if env.publicPath != "/ops" || env.apiPrefix != "/ops/api" {
		t.Fatalf("unexpected env: %+v", env)
	}
	if err := os.WriteFile(path, []byte("VITE_PUBLIC_PATH=/a\nVITE_PUBLIC_PATH=/b\nVITE_GLOB_API_URL_PREFIX=/api\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readProductionEnv(path); err == nil {
		t.Fatal("duplicate env key accepted")
	}
}

func TestNormalizeRoutePathRejectsUnsafeValues(t *testing.T) {
	for _, value := range []string{"admin", "//cdn.example.com/x", "/a?b", "/a#b", "/a/../b", "/a/\"b"} {
		if _, err := normalizeRoutePath(value, "test"); err == nil {
			t.Errorf("accepted unsafe path %q", value)
		}
	}
}

func TestValidateDist(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<script src="/ops/app.config.js"></script>`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 与真实 vite 产物一致：配置对象之后还有带花括号的 Object.defineProperty。
	realConfig := `window.__APP__={"VITE_GLOB_API_URL_PREFIX":"/ops/api"};Object.freeze(window.__APP__);Object.defineProperty(window,"__APP__",{configurable:false,writable:false,});`
	if err := os.WriteFile(filepath.Join(dir, "app.config.js"), []byte(realConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateDist(dir, "/ops", "/ops/api"); err != nil {
		t.Fatal(err)
	}
	if err := validateDist(dir, "/admin", "/admin"); err == nil || !strings.Contains(err.Error(), "不要使用 skipweb") {
		t.Fatalf("expected mismatch, got %v", err)
	}
}

func TestMergeProductionConfigOldConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	old := `system:
  appName: "my-app"
  debug: true
  mode: "develop"
router:
  admin:
    exceptLogin: ["/custom/login"]
    exceptAuth: ["/member/info"]
  websocket:
    prefix: "/old-socket"
server:
  address: ":7154"
database:
  default:
    debug: true
    link: "sqlite:keep.db"
token:
  secretKey: "user-secret"
`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mergeProductionConfig(path, productionEnv{publicPath: "/ops", apiPrefix: "/ops/api"}); err != nil {
		t.Fatal(err)
	}
	merged := parseYAML(t, path)
	for _, tc := range []struct {
		path []string
		want interface{}
	}{
		{[]string{"system", "appName"}, "my-app"},
		{[]string{"system", "mode"}, "product"},
		{[]string{"system", "debug"}, false},
		{[]string{"database", "default", "debug"}, false},
		{[]string{"database", "default", "link"}, "sqlite:keep.db"},
		{[]string{"token", "secretKey"}, "user-secret"},
		{[]string{"server", "address"}, ":7154"},
		{[]string{"router", "admin", "prefix"}, "/ops/api"},
		{[]string{"router", "admin", "publicPath"}, "/ops/"},
		{[]string{"router", "websocket", "prefix"}, "/ops/api/socket"},
		{[]string{"router", "websocket", "sameOrigin"}, true},
		{[]string{"server", "openapiPath"}, "/ops/api/api.json"},
	} {
		if got := nested(merged, tc.path...); got != tc.want {
			t.Errorf("%v = %#v, want %#v", tc.path, got, tc.want)
		}
	}
	auth := nested(merged, "router", "admin", "exceptAuth").([]interface{})
	if len(auth) != 4 {
		t.Fatalf("session exceptAuth not appended: %#v", auth)
	}
	// Explicit legacy trusted proxies are untouched, no empty rateLimit seeded.
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "rateLimit") {
		t.Fatalf("unexpected rateLimit seeding:\n%s", data)
	}
}

func TestMergeProductionConfigPreservesCustomPrefixNotice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	custom := `router:
  admin:
    prefix: "/custom-admin"
    publicPath: "/custom-ui/"
    exceptAuth: ["/my/route"]
`
	if err := os.WriteFile(path, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mergeProductionConfig(path, productionEnv{publicPath: "/ops", apiPrefix: "/ops/api"}); err != nil {
		t.Fatal(err)
	}
	merged := parseYAML(t, path)
	if got := nested(merged, "router", "admin", "prefix"); got != "/ops/api" {
		t.Fatalf("prefix = %#v", got)
	}
	if got := nested(merged, "router", "admin", "publicPath"); got != "/ops/" {
		t.Fatalf("publicPath = %#v", got)
	}
	auth := nested(merged, "router", "admin", "exceptAuth").([]interface{})
	if len(auth) != 4 || auth[0] != "/my/route" {
		t.Fatalf("user exceptAuth lost: %#v", auth)
	}
}

func TestSetScalarNonMappingParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	custom := "system: not-a-mapping\n"
	if err := os.WriteFile(path, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mergeProductionConfig(path, productionEnv{publicPath: "/admin", apiPrefix: "/admin"}); err == nil {
		t.Fatal("expected error for non-mapping parent")
	}
	data, _ := os.ReadFile(path)
	if string(data) != custom {
		t.Fatal("config modified on error")
	}
}

func TestCheckOutputAllowsDefaultBuild(t *testing.T) {
	root := t.TempDir()
	if err := checkOutput(filepath.Join(root, "build"), root, filepath.Join(root, "server"), filepath.Join(root, "web")); err != nil {
		t.Fatalf("default build rejected: %v", err)
	}
	for _, output := range []string{
		filepath.Join(root, "server", "dist"),
		filepath.Join(root, "web", "dist"),
	} {
		if err := checkOutput(output, root, filepath.Join(root, "server"), filepath.Join(root, "web")); err == nil {
			t.Errorf("accepted dangerous output %q", output)
		}
	}
}

func TestPublishReleasePreservesRuntimeData(t *testing.T) {
	base := t.TempDir()
	staging := filepath.Join(base, "staging")
	output := filepath.Join(base, "release")
	if err := os.MkdirAll(staging, dirPerm); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(staging, "config.yaml")
	for _, dir := range []string{
		filepath.Join(output, "config", "storage", "cert"),
		filepath.Join(output, "config", "storage", "cache"),
		filepath.Join(output, "config", "storage", "diskqueue"),
	} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(staging, "hotgo"), []byte("new-binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("system:\n  mode: product\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(output, "config", "storage", "cert", "keep.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	template := filepath.Join(base, "template")
	if err := os.MkdirAll(filepath.Join(template, "storage", "data"), dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(template, "storage", "data", "hotgo.sql"), []byte("seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishRelease(staging, configPath, template, output); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(output, "hotgo")); err != nil || string(data) != "new-binary" {
		t.Fatalf("binary not published: %q %v", data, err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" {
		t.Fatalf("runtime cert lost: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(output, "logs")); err != nil {
		t.Fatalf("empty logs not created: %v", err)
	}
	info, err := os.Stat(filepath.Join(output, "hotgo"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Fatal("binary not executable")
	}
}

func TestPublishReleaseRefreshesStorageData(t *testing.T) {
	base := t.TempDir()
	staging := filepath.Join(base, "staging")
	output := filepath.Join(base, "release")
	template := filepath.Join(base, "template")
	if err := os.MkdirAll(staging, dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "hotgo"), []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(staging, "config.yaml")
	if err := os.WriteFile(configPath, []byte("system:\n  mode: product\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 模板：新种子 + 新升级脚本（含子目录）。
	for rel, content := range map[string]string{
		filepath.Join("storage", "data", "hotgo.sql"):                    "new-seed",
		filepath.Join("storage", "data", "upgrade", "pay_reconcile.sql"): "upgrade-script",
		filepath.Join("storage", "data", "sqlite", "data.sql"):           "sqlite-seed",
	} {
		p := filepath.Join(template, rel)
		if err := os.MkdirAll(filepath.Dir(p), dirPerm); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 旧发布目录：陈旧种子 + 用户自留文件。
	oldData := filepath.Join(output, "config", "storage", "data")
	if err := os.MkdirAll(oldData, dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldData, "hotgo.sql"), []byte("stale-seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldData, "user-note.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishRelease(staging, configPath, template, output); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		filepath.Join("hotgo.sql"):                    "new-seed",
		filepath.Join("upgrade", "pay_reconcile.sql"): "upgrade-script",
		filepath.Join("sqlite", "data.sql"):           "sqlite-seed",
		filepath.Join("user-note.txt"):                "mine",
	} {
		data, err := os.ReadFile(filepath.Join(oldData, rel))
		if err != nil || string(data) != want {
			t.Fatalf("storage/data/%s = %q, want %q (err=%v)", rel, data, want, err)
		}
	}
}

func TestPublishReleaseRefreshesProtectedJsAssets(t *testing.T) {
	workspace := t.TempDir()
	staging := filepath.Join(workspace, "staging")
	template := filepath.Join(workspace, "template")
	output := filepath.Join(workspace, "build")
	for _, d := range []string{staging, template, output} {
		if err := os.MkdirAll(d, dirPerm); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(staging, "hotgo"), []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(staging, "config.yaml")
	if err := os.WriteFile(configPath, []byte("system:\n  mode: product\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsSrc := filepath.Join(template, "public", "resource", "js", "rapidoc-min.js")
	if err := os.MkdirAll(filepath.Dir(jsSrc), dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsSrc, []byte("new-rapidoc"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 模板未提供 storage/data 时不应影响已有的静态脚本刷新测试；refreshStorageData 要求目录存在，补空目录。
	if err := os.MkdirAll(filepath.Join(template, "storage", "data"), dirPerm); err != nil {
		t.Fatal(err)
	}
	oldJsDir := filepath.Join(output, "config", "public", "resource", "js")
	if err := os.MkdirAll(oldJsDir, dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := publishRelease(staging, configPath, template, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(oldJsDir, "rapidoc-min.js"))
	if err != nil || string(data) != "new-rapidoc" {
		t.Fatalf("published rapidoc-min.js = %q (err=%v), want new-rapidoc", data, err)
	}
}

func parseYAML(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]interface{}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("invalid merged yaml: %v\n%s", err, data)
	}
	return parsed
}
