package token

import (
	"net/http/httptest"
	"testing"

	"github.com/gogf/gf/v2/net/ghttp"
)

func TestAuthorizationTransport(t *testing.T) {
	for _, tc := range []struct {
		name     string
		header   string
		protocol string
		upgrade  bool
		want     string
	}{
		{name: "query-is-not-authentication"},
		{name: "raw-header", header: "local-header", want: "local-header"},
		{name: "bearer-header", header: "Bearer local-header", want: "local-header"},
		{name: "websocket-header", protocol: "hotgo, hotgo-auth.local-ws", upgrade: true, want: "local-ws"},
		{name: "protocol-on-http-is-ignored", protocol: "hotgo, hotgo-auth.local-ws"},
		{name: "query-on-websocket-is-ignored", upgrade: true},
		{name: "header-has-priority", header: "Bearer local-header", protocol: "hotgo-auth.local-ws", upgrade: true, want: "local-header"},
		{name: "ambiguous-protocols-are-rejected", protocol: "hotgo-auth.first, hotgo-auth.second", upgrade: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://example.test/socket?authorization=query-value", nil)
			req.Header.Set("Authorization", tc.header)
			req.Header.Set("Sec-WebSocket-Protocol", tc.protocol)
			if tc.upgrade {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "websocket")
			}
			if got := GetAuthorization(&ghttp.Request{Request: req}); got != tc.want {
				t.Fatalf("authorization=%q, want %q", got, tc.want)
			}
		})
	}
	if GetAuthorization(nil) != "" || GetAuthorization(&ghttp.Request{}) != "" {
		t.Fatal("empty request produced credentials")
	}
}
