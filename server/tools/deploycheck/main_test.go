package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckAllOnRepository(t *testing.T) {
	// Locate repository root from this source file.
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(dir, "..", "..", ".."))
	if err := checkAll(root); err != nil {
		t.Fatalf("checkAll(%s): %v", root, err)
	}
}

func TestCheckDockerfileRejectsBakedSecrets(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "deploy", "docker"), "Dockerfile", `FROM alpine
COPY build/config /app/config
COPY build/hotgo /app/hotgo
ENTRYPOINT ["./entrypoint.sh"]
`)
	if err := checkDockerfile(root); err == nil {
		t.Fatal("accepted Dockerfile that bakes config")
	}
}

func TestCheckEntrypointRejectsBackground(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "deploy", "docker"), "entrypoint.sh", "#!/bin/bash\n./hotgo &\ntail -f /dev/null\n")
	if err := checkEntrypoint(root); err == nil {
		t.Fatal("accepted background entrypoint")
	}
}

func TestCheckKustomizeRejectsInvalidYAML(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "deploy", "kustomize", "kustomize", "base")
	mustWrite(t, base, "kustomization.yaml", "resources:\n - deployment.yaml\n")
	mustWrite(t, base, "deployment.yaml", "apiVersion: apps/v1\nkind: Deployment\n  bad: indent\n")
	if err := checkKustomize(root); err == nil {
		t.Fatal("accepted invalid kustomize YAML")
	}
}

func mustWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(content, "\n", "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}
