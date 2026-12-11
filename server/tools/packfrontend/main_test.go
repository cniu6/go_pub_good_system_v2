package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadEnvValue(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), ".env.production")
	contents := "\ufeff# production paths\nexport VITE_PUBLIC_PATH='/ops-console/' # asset base\nVITE_GLOB_API_URL_PREFIX=\"/api-admin\" # API route\n"
	if err := os.WriteFile(envPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := readEnvValue(envPath, "VITE_PUBLIC_PATH")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/ops-console/" {
		t.Fatalf("readEnvValue() = %q, want %q", got, "/ops-console/")
	}

	apiPrefix, err := readEnvValue(envPath, "VITE_GLOB_API_URL_PREFIX")
	if err != nil {
		t.Fatal(err)
	}
	if apiPrefix != "/api-admin" {
		t.Fatalf("readEnvValue() API prefix = %q, want %q", apiPrefix, "/api-admin")
	}
}

func TestReadEnvValueRejectsDuplicate(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), ".env.production")
	if err := os.WriteFile(envPath, []byte("VITE_PUBLIC_PATH=/admin\nVITE_PUBLIC_PATH=/console\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnvValue(envPath, "VITE_PUBLIC_PATH"); err == nil {
		t.Fatal("readEnvValue() accepted a duplicate key")
	}
}

func TestResourcePrefix(t *testing.T) {
	tests := []struct {
		name       string
		publicPath string
		want       string
		wantErr    bool
	}{
		{name: "nested path", publicPath: "/ops-console/", want: "config/public/ops-console"},
		{name: "site root", publicPath: "/", want: "config/public"},
		{name: "relative path", publicPath: "ops-console", wantErr: true},
		{name: "external base", publicPath: "//cdn.example.com/app", wantErr: true},
		{name: "traversal", publicPath: "/../admin", wantErr: true},
		{name: "duplicate slash", publicPath: "/admin//assets", wantErr: true},
		{name: "multiple trailing slashes", publicPath: "/admin//", wantErr: true},
		{name: "query string", publicPath: "/admin?x=1", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := resourcePrefix(test.publicPath)
			if (err != nil) != test.wantErr {
				t.Fatalf("resourcePrefix(%q) error = %v, wantErr %t", test.publicPath, err, test.wantErr)
			}
			if err == nil && got != test.want {
				t.Fatalf("resourcePrefix(%q) = %q, want %q", test.publicPath, got, test.want)
			}
		})
	}
}
