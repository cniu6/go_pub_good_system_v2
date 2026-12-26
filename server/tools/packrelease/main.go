// Command packrelease publishes a prepared release binary and merged config
// into an output directory without deleting any existing runtime data.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	dirPerm  = 0o755
	filePerm = 0o600
)

type options struct {
	root           string
	serverDir      string
	webDir         string
	envPath        string
	distPath       string
	configTemplate string
	output         string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "packrelease:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	opts, err := parseArgs(args)
	if err != nil {
		return err
	}
	env, err := readProductionEnv(opts.envPath)
	if err != nil {
		return err
	}
	if err := validateDist(opts.distPath, env.publicPath, env.apiPrefix); err != nil {
		return err
	}
	if err := checkOutput(opts.output, opts.root, opts.serverDir, opts.webDir); err != nil {
		return err
	}
	if err := ensureOutputDir(opts.output); err != nil {
		return err
	}

	workspace, err := os.MkdirTemp("", "hotgo-pack-")
	if err != nil {
		return fmt.Errorf("创建隔离暂存目录失败: %w", err)
	}
	defer os.RemoveAll(workspace)
	staging := filepath.Join(workspace, "release")
	if err := os.MkdirAll(staging, dirPerm); err != nil {
		return err
	}

	// Binary from the build stage is in the parent of configTemplate.
	binarySrc := filepath.Join(filepath.Dir(absPath(opts.configTemplate)), "hotgo")
	if info, err := os.Stat(binarySrc); err != nil || info.IsDir() {
		return fmt.Errorf("隔离构建产物不存在：%s", binarySrc)
	}
	if err := copyFile(binarySrc, filepath.Join(staging, "hotgo")); err != nil {
		return err
	}

	// Prepare merged config from previous output (or template for first run).
	configPath := filepath.Join(staging, "config.yaml")
	previousConfig := filepath.Join(absPath(opts.output), "config", "config.yaml")
	base := filepath.Join(absPath(opts.configTemplate), "config.example.yaml")
	if _, err := os.Stat(previousConfig); err == nil {
		base = previousConfig
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("读取现有配置失败: %w", err)
	}
	if err := copyFile(base, configPath); err != nil {
		return err
	}
	if err := warnPrefixChange(base, configPath, env); err != nil {
		return err
	}
	if err := mergeProductionConfig(configPath, env); err != nil {
		return fmt.Errorf("更新生产配置失败: %w", err)
	}
	if err := validateRelease(configPath, env); err != nil {
		return err
	}

	return publishRelease(staging, configPath, opts.configTemplate, opts.output)
}

func parseArgs(args []string) (options, error) {
	var opts options
	for i := 0; i < len(args); i++ {
		key, value, ok := strings.Cut(args[i], "=")
		if !ok {
			return opts, fmt.Errorf("参数错误: %q（请用 --key=value）", args[i])
		}
		switch key {
		case "--root":
			opts.root = value
		case "--server":
			opts.serverDir = value
		case "--web":
			opts.webDir = value
		case "--env":
			opts.envPath = value
		case "--dist":
			opts.distPath = value
		case "--config-template":
			opts.configTemplate = value
		case "--output", "--out":
			opts.output = value
		default:
			return opts, fmt.Errorf("未知参数: %q", key)
		}
	}
	for name, value := range map[string]string{
		"--root": opts.root, "--server": opts.serverDir, "--web": opts.webDir,
		"--env": opts.envPath, "--dist": opts.distPath,
		"--config-template": opts.configTemplate, "--output": opts.output,
	} {
		if value == "" {
			return opts, fmt.Errorf("缺少必填参数 %s", name)
		}
	}
	return opts, nil
}

type productionEnv struct{ publicPath, apiPrefix string }

func readProductionEnv(path string) (productionEnv, error) {
	var env productionEnv
	data, err := os.ReadFile(absPath(path))
	if err != nil {
		return env, err
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, raw, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "VITE_PUBLIC_PATH" && key != "VITE_GLOB_API_URL_PREFIX" {
			continue
		}
		if _, dup := values[key]; dup {
			return env, fmt.Errorf("%s 重复配置", key)
		}
		raw = strings.TrimSpace(raw)
		value := raw
		if len(raw) > 0 && (raw[0] == '\'' || raw[0] == '"') {
			closing := strings.IndexByte(raw[1:], raw[0])
			if closing < 0 {
				return env, fmt.Errorf("%s 引号未闭合", key)
			}
			value = raw[1 : closing+1]
		} else if comment := strings.Index(raw, " #"); comment >= 0 {
			value = strings.TrimSpace(raw[:comment])
		}
		if value == "" {
			return env, fmt.Errorf("%s 不能为空", key)
		}
		values[key] = value
	}
	for _, key := range []string{"VITE_PUBLIC_PATH", "VITE_GLOB_API_URL_PREFIX"} {
		if values[key] == "" {
			return env, fmt.Errorf("%s 未配置", key)
		}
	}
	publicPath, err := normalizeRoutePath(values["VITE_PUBLIC_PATH"], "VITE_PUBLIC_PATH")
	if err != nil {
		return env, err
	}
	apiPrefix, err := normalizeRoutePath(values["VITE_GLOB_API_URL_PREFIX"], "VITE_GLOB_API_URL_PREFIX")
	if err != nil {
		return env, err
	}
	return productionEnv{publicPath: publicPath, apiPrefix: apiPrefix}, nil
}

func normalizeRoutePath(value, name string) (string, error) {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsAny(value, `\?#"'`) {
		return "", fmt.Errorf("%s 必须是以 / 开头的站内路径: %q", name, value)
	}
	clean := strings.TrimSuffix(value, "/")
	if clean == "" {
		return "", nil
	}
	if clean != filepath.ToSlash(filepath.Clean(clean)) {
		return "", fmt.Errorf("%s 含相对或重复路径段: %q", name, value)
	}
	return clean, nil
}

// validateDist verifies the frontend release artifact contract:
// index.html references <publicPath>/app.config.js and app.config.js carries
// VITE_GLOB_API_URL_PREFIX matching .env.production.
func validateDist(distPath, publicPath, apiPrefix string) error {
	dist := absPath(distPath)
	index := filepath.Join(dist, "index.html")
	config := filepath.Join(dist, "app.config.js")
	for _, path := range []string{index, config} {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("前端产物缺失 %s：请运行 build.bat 重新构建前端，不要使用 skipweb", path)
		}
	}
	indexData, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	if !strings.Contains(string(indexData), publicPath+"/app.config.js") {
		return fmt.Errorf("前端页面路径与 VITE_PUBLIC_PATH=%s 不一致：请重新构建前端，不要使用 skipweb", publicPath)
	}
	configData, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	start := strings.Index(string(configData), "{")
	if start < 0 {
		return fmt.Errorf("前端 app.config.js 格式无效：请重新构建前端")
	}
	// 构建产物在配置对象之后还有 Object.defineProperty(..., {configurable:false,...})，
	// 只解码第一个 JSON 对象，不能取到最后一个右花括号。
	var built map[string]interface{}
	if err := json.NewDecoder(strings.NewReader(string(configData)[start:])).Decode(&built); err != nil {
		return fmt.Errorf("前端 app.config.js 无法解析: %w", err)
	}
	prefix, ok := built["VITE_GLOB_API_URL_PREFIX"].(string)
	if !ok {
		return fmt.Errorf("前端 app.config.js 缺少 VITE_GLOB_API_URL_PREFIX")
	}
	normalized, err := normalizeRoutePath(prefix, "前端产物 API 前缀")
	if err != nil {
		return err
	}
	if normalized != apiPrefix {
		return fmt.Errorf("前端 API 前缀 %q 与 .env.production 的 %q 不一致：请重新构建前端，不要使用 skipweb", normalized, apiPrefix)
	}
	return nil
}

// warnPrefixChange reports old -> new entry prefixes before replacing config.
// The binary and config are switched together; the operator must roll back
// both if the new entry point is wrong.
func warnPrefixChange(previousPath, stagedPath string, env productionEnv) error {
	data, err := os.ReadFile(previousPath)
	if err != nil {
		return err
	}
	var parsed map[string]interface{}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return err
	}
	oldPrefix, _ := nested(parsed, "router", "admin", "prefix").(string)
	oldPublic, _ := nested(parsed, "router", "admin", "publicPath").(string)
	newPublic := env.publicPath + "/"
	if env.publicPath == "" {
		newPublic = "/"
	}
	if oldPrefix != "" && oldPrefix != env.apiPrefix {
		fmt.Printf("提示：管理 API 前缀 %q -> %q；前端与后端将一起切换，回滚时请同时恢复旧程序和配置。\n", oldPrefix, env.apiPrefix)
	}
	if oldPublic != "" && oldPublic != newPublic {
		fmt.Printf("提示：后台入口 %q -> %q；请同步更新反向代理与访问书签。\n", oldPublic, newPublic)
	}
	_ = stagedPath
	return nil
}

// mergeProductionConfig applies deployment-routing keys to config.yaml while
// preserving all user values. It adds missing whitelists and does not seed an
// empty rateLimit tree, so legacy trusted proxies remain effective.
func mergeProductionConfig(path string, env productionEnv) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return fmt.Errorf("解析 config.yaml 失败: %w", err)
	}
	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("config.yaml 顶层必须是 YAML 映射")
	}
	root := node.Content[0]
	publicPath := env.publicPath + "/"
	if env.publicPath == "" {
		publicPath = "/"
	}
	for _, patch := range []struct{ path, value string }{
		{"system.mode", "product"},
		{"system.debug", "false"},
		{"database.default.debug", "false"},
		{"router.admin.prefix", env.apiPrefix},
		{"router.admin.publicPath", publicPath},
		{"router.websocket.prefix", joinRoute(env.apiPrefix, "socket")},
		{"router.websocket.sameOrigin", "true"},
		{"server.openapiPath", joinRoute(env.apiPrefix, "api.json")},
		{"server.swaggerPath", joinRoute(env.apiPrefix, "swagger")},
	} {
		if err := setScalar(root, patch.path, patch.value); err != nil {
			return err
		}
	}

	ensureExceptAuth(root)
	out, err := yaml.Marshal(&node)
	if err != nil {
		return err
	}
	return atomicWriteFile(path, out, filePerm)
}

func joinRoute(prefix, suffix string) string {
	if prefix == "" {
		return "/" + suffix
	}
	return prefix + "/" + suffix
}

// setScalar sets a scalar at a dotted path. Non-mapping intermediate nodes are
// replaced with a mapping only when the whole branch is absent; existing
// non-mapping nodes are left untouched with a clear error path.
func setScalar(root *yaml.Node, dottedPath, value string) error {
	parts := strings.Split(dottedPath, ".")
	parent := root
	for _, part := range parts[:len(parts)-1] {
		child := mapValue(parent, part)
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: part}, child)
		}
		if child.Kind != yaml.MappingNode {
			return fmt.Errorf("配置字段 %s 不是映射，无法设置 %s", part, dottedPath)
		}
		parent = child
	}
	key := parts[len(parts)-1]
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value != key {
			continue
		}
		existing := parent.Content[i+1]
		if existing.Kind != yaml.ScalarNode || existing.Alias != nil {
			return fmt.Errorf("配置字段 %s 不是标量", dottedPath)
		}
		// Preserve YAML boolean type for true/false; otherwise use string.
		if value == "true" || value == "false" {
			parent.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: value}
		} else {
			parent.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
		}
		return nil
	}
	var tag string = "!!str"
	if value == "true" || value == "false" {
		tag = "!!bool"
	}
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value})
	return nil
}

func mapValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// Session-related auth exceptions introduced in newer releases. Old configs
// may already have a shorter list; append only the missing entries.
var sessionExceptAuth = []string{
	"/site/sessionList", "/site/kickSession", "/site/updateLoginMode",
}

func ensureExceptAuth(root *yaml.Node) {
	admin := mapValue(mapValue(root, "router"), "admin")
	if admin == nil || admin.Kind != yaml.MappingNode {
		return
	}
	existing := mapValue(admin, "exceptAuth")
	if existing == nil || existing.Kind != yaml.SequenceNode {
		return
	}
	have := map[string]bool{}
	for _, item := range existing.Content {
		if item.Kind == yaml.ScalarNode {
			have[item.Value] = true
		}
	}
	for _, route := range sessionExceptAuth {
		if !have[route] {
			existing.Content = append(existing.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: route})
		}
	}
}

func validateRelease(path string, env productionEnv) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var parsed map[string]interface{}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return err
	}
	for _, tc := range []struct {
		path []string
		want interface{}
	}{
		{[]string{"system", "mode"}, "product"},
		{[]string{"router", "admin", "prefix"}, env.apiPrefix},
		{[]string{"router", "admin", "publicPath"}, env.publicPath + "/"},
		{[]string{"router", "websocket", "prefix"}, joinRoute(env.apiPrefix, "socket")},
	} {
		if got := nested(parsed, tc.path...); got != tc.want {
			return fmt.Errorf("合并后 %v = %#v，期望 %#v", tc.path, got, tc.want)
		}
	}
	return nil
}

func nested(root map[string]interface{}, keys ...string) interface{} {
	var current interface{} = root
	for _, key := range keys {
		m, ok := current.(map[string]interface{})
		if !ok {
			return nil
		}
		current = m[key]
	}
	return current
}

// checkOutput only refuses paths inside the source directories. The default
// <repo>/build is allowed; a partial staging directory can never shadow source.
func checkOutput(output, root, serverDir, webDir string) error {
	out, err := filepath.Abs(absPath(output))
	if err != nil {
		return err
	}
	out = filepath.Clean(out)
	for _, dir := range []string{serverDir, webDir} {
		abs, err := filepath.Abs(absPath(dir))
		if err != nil {
			return err
		}
		abs = filepath.Clean(abs)
		if out == abs || within(out, abs) {
			return fmt.Errorf("拒绝危险输出路径：%s 位于源码目录 %s 内", out, abs)
		}
	}
	return nil
}

func within(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func absPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	wd, _ := os.Getwd()
	return filepath.Join(wd, path)
}

func ensureOutputDir(output string) error {
	info, err := os.Lstat(absPath(output))
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("输出路径不是目录：%s", output)
		}
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(absPath(output), dirPerm)
	}
	return err
}

// publishRelease replaces config and binary together. Config is written first
// with a rollback copy; if the binary swap fails, the old config is restored.
// Runtime data (certs, cache, diskqueue, uploads, logs) is never deleted.
func publishRelease(staging, configPath, configTemplate, output string) error {
	out := absPath(output)
	configDir := filepath.Join(out, "config")
	if err := os.MkdirAll(configDir, dirPerm); err != nil {
		return err
	}
	configDest := filepath.Join(configDir, "config.yaml")

	// Keep a backup of the previous config for rollback.
	var backup string
	if data, err := os.ReadFile(configDest); err == nil {
		f, err := os.CreateTemp(configDir, ".config-old-*.bak")
		if err != nil {
			return err
		}
		backup = f.Name()
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		f.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(backup)

	// Write new config atomically.
	newConfig, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if err := atomicWriteFile(configDest, newConfig, filePerm); err != nil {
		return err
	}

	// Replace binary atomically; on failure restore old config.
	tmp, err := os.CreateTemp(out, ".hotgo-*.tmp")
	if err != nil {
		if backup != "" {
			_ = atomicWriteFile(configDest, mustRead(backup), filePerm)
		}
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)
	if err := copyFile(filepath.Join(staging, "hotgo"), tmpName); err != nil {
		if backup != "" {
			_ = atomicWriteFile(configDest, mustRead(backup), filePerm)
		}
		return err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		if backup != "" {
			_ = atomicWriteFile(configDest, mustRead(backup), filePerm)
		}
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(out, "hotgo")); err != nil {
		if backup != "" {
			_ = atomicWriteFile(configDest, mustRead(backup), filePerm)
		}
		return err
	}

	// Runtime directories: create if missing, never delete.
	for _, dir := range []string{
		filepath.Join(configDir, "storage", "cache"),
		filepath.Join(configDir, "storage", "diskqueue"),
		filepath.Join(configDir, "storage", "cert"),
		filepath.Join(out, "logs"),
	} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return err
		}
	}

	// 数据库初始化种子与存量升级脚本属于发布产物而非运行数据：
	// 每次发布都刷新，否则旧 build/config/storage/data 会让新装库缺表缺配置。
	if err := refreshStorageData(filepath.Join(absPath(configTemplate), "storage", "data"), filepath.Join(configDir, "storage", "data")); err != nil {
		return fmt.Errorf("刷新数据库种子与升级脚本失败: %w", err)
	}
	// RapiDoc 等受保护的静态资源脚本属于发布产物：每次发布同步刷新，
	// 否则已存在的 build/config/public/resource/js 仍缺新引入的脚本文件。
	for _, rel := range []string{filepath.Join("resource", "js")} {
		src := filepath.Join(absPath(configTemplate), "public", rel)
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			if err := refreshStorageData(src, filepath.Join(configDir, "public", rel)); err != nil {
				return fmt.Errorf("刷新受保护静态脚本失败: %w", err)
			}
		}
	}
	return nil
}

// refreshStorageData 将模板中的 storage/data 整目录镜像到发布目录（只增改、不删除多余文件）。
func refreshStorageData(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("模板缺少数据库种子目录：%s", src)
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, dirPerm)
		}
		return copyFile(path, target)
	})
}

func mustRead(path string) []byte {
	data, _ := os.ReadFile(path)
	return data
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, filePerm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
