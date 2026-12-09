package common

import "testing"

func TestCheckSyncRedirectRejectsExternalNormalization(t *testing.T) {
	cases := []struct {
		name     string
		redirect string
		wantErr  bool
	}{
		{name: "relative path", redirect: "/admin/profile"},
		{name: "same origin", redirect: "https://example.com/admin/profile"},
		{name: "same origin case insensitive", redirect: "HTTPS://EXAMPLE.COM/admin/profile"},
		{name: "protocol relative", redirect: "//evil.example/phish", wantErr: true},
		{name: "backslash authority", redirect: `\\evil.example\phish`, wantErr: true},
		{name: "single backslash", redirect: `\evil.example`, wantErr: true},
		{name: "encoded backslash", redirect: "%5C%5Cevil.example%2Fphish", wantErr: true},
		{name: "encoded protocol relative", redirect: "%2F%2Fevil.example/phish", wantErr: true},
		{name: "javascript scheme", redirect: "javascript:alert(1)", wantErr: true},
		{name: "data scheme", redirect: "data:text/html,phish", wantErr: true},
		{name: "foreign host", redirect: "https://evil.example/phish", wantErr: true},
		{name: "foreign scheme", redirect: "http://example.com/phish", wantErr: true},
		{name: "userinfo", redirect: "https://user@example.com/phish", wantErr: true},
		{name: "leading whitespace", redirect: " /admin/profile", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSyncRedirect(tc.redirect, "https://example.com")
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkSyncRedirect(%q) err=%v, wantErr=%v", tc.redirect, err, tc.wantErr)
			}
		})
	}
}
