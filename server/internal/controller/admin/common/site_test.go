package common

import (
	"context"
	"testing"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
)

func TestGetWsAddrUsesConfiguredSameOriginPath(t *testing.T) {
	cfg := g.Cfg()
	original := cfg.GetAdapter()
	t.Cleanup(func() { cfg.SetAdapter(original) })

	for _, route := range []string{"/socket", "/admin/socket", "/ops/console/socket"} {
		t.Run(route, func(t *testing.T) {
			adapter, err := gcfg.NewAdapterContent("router:\n  websocket:\n    sameOrigin: true\n    prefix: " + route + "\n")
			if err != nil {
				t.Fatal(err)
			}
			cfg.SetAdapter(adapter)

			// 同源地址只依赖注册路径，不从反代后的 HTTP 请求或数据库拼接外部地址。
			if got := Site.getWsAddr(context.Background(), nil); got != route {
				t.Fatalf("getWsAddr() = %q, want %q", got, route)
			}
		})
	}
}
