package location_test

import (
	"net/http/httptest"
	"testing"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/library/hgrds/ratelimit"
	"hotgo/internal/library/location"
)

func TestGetClientIpUsesEffectiveTrustedProxiesAndLegacyFallback(t *testing.T) {
	cfg := g.Cfg()
	original := cfg.GetAdapter()
	t.Cleanup(func() { cfg.SetAdapter(original) })

	adapter, err := gcfg.NewAdapterContent("rateLimit:\n  trustedProxies: [192.0.2.10]\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(adapter)

	ratelimit.SetEffectiveTrustedProxies([]string{"192.0.2.10"})
	req := httptest.NewRequest("GET", "http://example.test/", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.8")
	r := &ghttp.Request{Request: req}
	if got := location.GetClientIp(r); got != "203.0.113.8" {
		t.Fatalf("published proxy snapshot not honored: %s", got)
	}

	// 显式空列表不回退到 YAML，也不信任转发头。
	ratelimit.SetEffectiveTrustedProxies([]string{})
	if got := location.GetClientIp(r); got != "192.0.2.10" {
		t.Fatalf("explicit empty snapshot must not trust forwarded header: %s", got)
	}
}
