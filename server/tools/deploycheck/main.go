// Command deploycheck performs offline static checks on deployment assets:
// Dockerfile, entrypoint, .dockerignore, gf docker defaults, Makefile targets
// and kustomize manifests. It never builds images, applies manifests or calls
// external services.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	if err := checkAll(root); err != nil {
		fmt.Fprintln(os.Stderr, "deploycheck:", err)
		os.Exit(1)
	}
	fmt.Println("部署资源静态检查通过")
}

func checkAll(root string) error {
	checks := []func(string) error{
		checkDockerfile,
		checkEntrypoint,
		checkDockerignore,
		checkGFDocker,
		checkMakefile,
		checkKustomize,
	}
	var problems []string
	for _, check := range checks {
		if err := check(root); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func read(root, rel string) (string, error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", rel, err)
	}
	return string(data), nil
}

func checkDockerfile(root string) error {
	text, err := read(root, "deploy/docker/Dockerfile")
	if err != nil {
		return err
	}
	for _, want := range []string{"COPY build/hotgo", "COPY deploy/docker/entrypoint.sh", "ENTRYPOINT [\"./entrypoint.sh\"]", "mkdir -p"} {
		if !strings.Contains(text, want) {
			return fmt.Errorf("Dockerfile 缺少 %q", want)
		}
	}
	activeLines := []string{}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			activeLines = append(activeLines, trimmed)
		}
	}
	for _, forbidden := range []string{"ADD ./build/config", "COPY build/config", "config.yaml", "*.pem", "entrypoint.sh &", "tail -f /dev/null"} {
		for _, line := range activeLines {
			if strings.Contains(line, forbidden) {
				return fmt.Errorf("Dockerfile 不应包含 %q", forbidden)
			}
		}
	}
	if strings.Contains(text, "\r") {
		return fmt.Errorf("Dockerfile 必须使用 LF 换行")
	}
	return nil
}

func checkEntrypoint(root string) error {
	text, err := read(root, "deploy/docker/entrypoint.sh")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(text, "#!/bin/sh\n") || !strings.Contains(text, "exec ./hotgo") {
		return fmt.Errorf("entrypoint.sh 必须以 sh 前台 exec 启动 hotgo")
	}
	if strings.Contains(text, "\r") || strings.Contains(text, "&") || strings.Contains(text, "tail -f") {
		return fmt.Errorf("entrypoint.sh 必须 LF 且不得后台化或 tail 保活")
	}
	return nil
}

func checkDockerignore(root string) error {
	text, err := read(root, ".dockerignore")
	if err != nil {
		return err
	}
	for _, want := range []string{"**/config.yaml", "**/*.pem", "**/*.key", "**/storage", "**/logs", "!build/hotgo"} {
		if !strings.Contains(text, want) {
			return fmt.Errorf(".dockerignore 缺少 %q", want)
		}
	}
	return nil
}

func checkGFDocker(root string) error {
	text, err := read(root, "server/internal/library/hggen/internal/cmd/cmd_docker.go")
	if err != nil {
		return err
	}
	for _, want := range []string{
		`d:"deploy/docker/Dockerfile"`, `d:"deploy/docker/docker.sh"`,
	} {
		if !strings.Contains(text, want) {
			return fmt.Errorf("gf docker 默认路径或构建上下文不正确：缺少 %q", want)
		}
	}
	if strings.Contains(text, "manifest/docker/Dockerfile") {
		return fmt.Errorf("gf docker 仍引用旧 manifest 路径")
	}
	return nil
}

func checkMakefile(root string) error {
	text, err := read(root, "server/Makefile")
	if err != nil {
		return err
	}
	for _, want := range []string{
		"kustomize.render", "deploy: kustomize.render",
		"docker build -f deploy/docker/Dockerfile",
		"test -f $(ROOT_DIR)/../build/hotgo",
	} {
		if !strings.Contains(text, want) {
			return fmt.Errorf("Makefile 缺少 %q", want)
		}
	}
	if strings.Contains(text, "manifest/deploy/kustomize") {
		return fmt.Errorf("Makefile 仍引用旧 manifest 路径")
	}
	return nil
}

func checkKustomize(root string) error {
	base := filepath.Join(root, "deploy", "kustomize", "kustomize")
	for _, name := range []string{
		"base/kustomization.yaml", "base/deployment.yaml", "base/service.yaml",
		"overlays/develop/kustomization.yaml", "overlays/develop/configmap.yaml",
		"overlays/develop/deployment.yaml",
	} {
		path := filepath.Join(base, filepath.FromSlash(name))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("读取 kustomize 文件失败 %s: %w", name, err)
		}
		var docs []map[string]interface{}
		decoder := yaml.NewDecoder(strings.NewReader(string(data)))
		for {
			var doc map[string]interface{}
			err := decoder.Decode(&doc)
			if err != nil {
				break
			}
			if len(doc) > 0 {
				docs = append(docs, doc)
			}
		}
		if len(docs) != 1 {
			return fmt.Errorf("kustomize 文件 %s 不是单文档合法 YAML", name)
		}
		if strings.Contains(string(data), "\r") {
			return fmt.Errorf("kustomize 文件 %s 必须使用 LF", name)
		}
	}

	baseDeploy, err := read(root, "deploy/kustomize/kustomize/base/deployment.yaml")
	if err != nil {
		return err
	}
	for _, want := range []string{"mountPath: /app/config/config.yaml", "subPath: config.yaml", "mountPath: /app/logs", "containerPort: 8000"} {
		if !strings.Contains(baseDeploy, want) {
			return fmt.Errorf("kustomize base deployment 缺少 %q", want)
		}
	}
	overlay, err := read(root, "deploy/kustomize/kustomize/overlays/develop/kustomization.yaml")
	if err != nil {
		return err
	}
	if !strings.Contains(overlay, "- ../../base") || strings.Contains(overlay, "patchesStrategicMerge") {
		return fmt.Errorf("overlay kustomization 引用或补丁字段不正确")
	}
	return nil
}
