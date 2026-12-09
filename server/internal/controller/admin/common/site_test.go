package common

import (
	"context"
	"reflect"
	"testing"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
)

// TestSessionEndpointsAreNotOnPublicSite 固化会话端点与公开 Site 的隔离：
// 公开 Site 在 AdminAuth 之前绑定，不能暴露任何会话/登录模式方法。
func TestSessionEndpointsAreNotOnPublicSite(t *testing.T) {
	for _, name := range []string{"SessionList", "KickSession", "UpdateLoginMode"} {
		if _, ok := reflect.TypeOf(cSite{}).MethodByName(name); ok {
			t.Fatalf("public Site must not expose %s", name)
		}
		if _, ok := reflect.TypeOf(&cSession{}).MethodByName(name); !ok {
			t.Fatalf("authenticated Session controller must expose %s", name)
		}
	}
}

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
