package sys

import (
	"strings"
	"testing"

	"github.com/gogf/gf/v2/encoding/gjson"
)

func TestHandshakeCredentialsAreRedacted(t *testing.T) {
	for _, key := range []string{"Sec-WebSocket-Protocol", "sec-websocket-protocol", "SEC-WEBSOCKET-PROTOCOL", "aUtHoRiZaTiOn"} {
		t.Run(key, func(t *testing.T) {
			data := gjson.New(map[string]any{key: "local-test-credential", "User-Agent": "local-client"})
			if got := redactSensitiveJson(data).String(); strings.Contains(got, "local-test-credential") {
				t.Fatal("recursive redaction retained a handshake credential")
			}
			filtered := NewSysLog().SimplifyHeaderParams(gjson.New(map[string]any{key: "local-test-credential", "User-Agent": "local-client"}))
			if got := filtered.String(); !filtered.Get(key).IsNil() || strings.Contains(got, "local-test-credential") || !strings.Contains(got, "local-client") {
				t.Fatal("header redaction leaked credentials or removed ordinary headers")
			}
		})
	}
}
