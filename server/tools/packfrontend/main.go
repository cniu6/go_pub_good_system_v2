package main

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gogf/gf/v2/os/gres"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "用法: packfrontend <前端目录> <输出Go文件> <生产环境文件>")
		os.Exit(2)
	}

	source := filepath.Clean(os.Args[1])
	destination := filepath.Clean(os.Args[2])
	envPath := filepath.Clean(os.Args[3])
	publicPath, err := readEnvValue(envPath, "VITE_PUBLIC_PATH")
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取前端公开路径失败: %v\n", err)
		os.Exit(1)
	}
	prefix, err := resourcePrefix(publicPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "前端公开路径无效: %v\n", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "创建资源包目录失败: %v\n", err)
		os.Exit(1)
	}
	if err := gres.PackToGoFileWithOption(source, destination, "packed", gres.Option{Prefix: prefix}); err != nil {
		fmt.Fprintf(os.Stderr, "打包前端资源失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("前端资源已嵌入: %s -> %s (prefix=%s)\n", source, destination, prefix)
}

func readEnvValue(envPath, name string) (string, error) {
	file, err := os.Open(envPath)
	if err != nil {
		return "", fmt.Errorf("打开 %s: %w", envPath, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	value := ""
	found := false
	for scanner.Scan() {
		line := strings.TrimPrefix(strings.TrimSpace(scanner.Text()), "\ufeff")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, rawValue, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != name {
			continue
		}
		if found {
			return "", fmt.Errorf("%s 在 %s 中重复配置", name, envPath)
		}

		rawValue = strings.TrimSpace(rawValue)
		value = rawValue
		if len(rawValue) > 0 && (rawValue[0] == '"' || rawValue[0] == '\'') {
			closing := strings.IndexByte(rawValue[1:], rawValue[0])
			if closing < 0 {
				return "", fmt.Errorf("%s 在 %s 中引号未闭合", name, envPath)
			}
			closing++
			value = rawValue[1:closing]
			suffix := strings.TrimSpace(rawValue[closing+1:])
			if suffix != "" && !strings.HasPrefix(suffix, "#") {
				return "", fmt.Errorf("%s 在 %s 中引号后包含无效内容", name, envPath)
			}
		} else if comment := strings.Index(rawValue, " #"); comment >= 0 {
			value = strings.TrimSpace(rawValue[:comment])
		}
		if value == "" {
			return "", fmt.Errorf("%s 在 %s 中不能为空", name, envPath)
		}
		found = true
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("读取 %s: %w", envPath, err)
	}
	if !found {
		return "", fmt.Errorf("%s 未在 %s 中配置", name, envPath)
	}
	return value, nil
}

func resourcePrefix(publicPath string) (string, error) {
	if !strings.HasPrefix(publicPath, "/") || strings.HasPrefix(publicPath, "//") || strings.ContainsAny(publicPath, `\\?#\"'`) {
		return "", fmt.Errorf("VITE_PUBLIC_PATH 必须是以 / 开头的站内路径: %q", publicPath)
	}

	normalized := strings.TrimSuffix(publicPath, "/")
	if normalized == "" {
		return "config/public", nil
	}
	if path.Clean(normalized) != normalized {
		return "", fmt.Errorf("VITE_PUBLIC_PATH 包含重复或相对路径段: %q", publicPath)
	}

	relative := strings.TrimPrefix(normalized, "/")
	return filepath.ToSlash(filepath.Join("config/public", filepath.FromSlash(relative))), nil
}
