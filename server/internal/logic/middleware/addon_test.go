package middleware

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/consts"
	"hotgo/internal/model"
)

func TestNestedModulePrefixAndUnknownAddon(t *testing.T) {
	cfg := g.Cfg()
	old := cfg.GetAdapter()
	t.Cleanup(func() { cfg.SetAdapter(old) })
	adapter, err := gcfg.NewAdapterContent("router:\n  admin:\n    prefix: /ops/admin\n  websocket:\n    prefix: /ops/admin/socket\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(adapter)
	for path, want := range map[string]string{
		"/ops/admin": consts.AppAdmin, "/ops/admin/socket/": consts.AppWebSocket,
		"/ops/admin/socket-other": consts.AppAdmin, "/ops/administrator": "ops",
	} {
		if got := getModule(path); got != want {
			t.Fatalf("module %q = %q, want %q", path, got, want)
		}
	}
	m := NewMiddleware()
	s := g.Server(fmt.Sprintf("addon-404-%d", time.Now().UnixNano()))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	s.BindMiddleware("/*any", m.Ctx, m.ResponseHandler, m.Addon)
	s.BindHandler("/ops/admin/unknown/endpoint", func(r *ghttp.Request) { r.Response.Write("unexpected handler") })
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/ops/admin/unknown/endpoint", s.GetListenedPort()))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	var result model.Response
	if err != nil || resp.StatusCode != http.StatusNotFound || json.Unmarshal(body, &result) != nil || result.Code != gcode.CodeNotFound.Code() {
		t.Fatalf("unexpected response %d %s, err=%v", resp.StatusCode, body, err)
	}
}
