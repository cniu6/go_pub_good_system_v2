package cache

import (
	"context"
	"testing"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
)

func useCacheConfig(t *testing.T, content string) {
	t.Helper()
	cfg := g.Cfg()
	previousConfig, previousCache, previousMode := cfg.GetAdapter(), cache, mode
	adapter, err := gcfg.NewAdapterContent(content)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(adapter)
	t.Cleanup(func() {
		if cache != nil && cache != previousCache {
			_ = cache.Close(context.Background())
		}
		cache, mode = previousCache, previousMode
		cfg.SetAdapter(previousConfig)
	})
}

func TestAutoDevelopmentWithoutDatabaseOrRedis(t *testing.T) {
	useCacheConfig(t, "cache:\n  adapter: auto\nsystem:\n  mode: develop\n  isCluster: false\n")
	if err := SetAdapter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if Mode() != "memory" {
		t.Fatalf("mode=%q", Mode())
	}
	if err := Instance().Set(context.Background(), "cache-test", "value", 0); err != nil {
		t.Fatal(err)
	}
	value, err := Instance().Get(context.Background(), "cache-test")
	if err != nil || value.String() != "value" {
		t.Fatalf("get=%v err=%v", value, err)
	}
}

func TestFailedInitializationPreservesCurrentCache(t *testing.T) {
	cases := []struct{ name, config string }{
		{"production auto", "cache:\n  adapter: auto\nsystem:\n  mode: product\n"},
		{"cluster auto", "cache:\n  adapter: auto\nsystem:\n  isCluster: true\n"},
		{"cluster file", "cache:\n  adapter: file\n  fileDir: ./unused\nsystem:\n  isCluster: true\n"},
		{"cluster sql", "cache:\n  adapter: sql\nsystem:\n  isCluster: true\n"},
		{"explicit redis", "cache:\n  adapter: redis\n"},
		{"explicit sql", "cache:\n  adapter: sql\n"},
		{"invalid mode", "cache:\n  adapter: redsi\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useCacheConfig(t, tc.config)
			previousCache, previousMode := cache, mode
			if err := SetAdapter(context.Background()); err == nil {
				t.Fatal("invalid/unavailable cache configuration succeeded")
			}
			if cache != previousCache || mode != previousMode {
				t.Fatal("failed initialization published a new cache")
			}
		})
	}
}

func TestFileCacheCanInitializeWithoutBusinessDatabase(t *testing.T) {
	dir := t.TempDir()
	useCacheConfig(t, "cache:\n  adapter: file\n  fileDir: '"+dir+"'\nsystem:\n  mode: develop\n")
	if err := SetAdapter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if Mode() != "file" {
		t.Fatalf("mode=%q", Mode())
	}
}
