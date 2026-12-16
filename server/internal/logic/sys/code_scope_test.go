package sys

import (
	"context"
	"strings"
	"testing"

	"hotgo/internal/library/token"
	"hotgo/internal/model"
)

func withCodeSecret(t *testing.T) {
	t.Helper()
	old := token.GetConfig()
	t.Cleanup(func() { token.SetConfig(old) })
	token.SetConfig(&model.TokenConfig{SecretKey: "local-code-secret", Expires: 3600})
}

func TestCodeDigestBindsScopeTargetAndOperator(t *testing.T) {
	withCodeSecret(t)
	ctx := context.Background()
	salt, err := newCodeSalt()
	if err != nil || salt == "" {
		t.Fatalf("salt: %q %v", salt, err)
	}
	stored, err := hashCode(ctx, "123456", salt, codeScopeBind, "13800138000", 42)
	if err != nil || !strings.HasPrefix(stored, codeDigestPrefix) || strings.Contains(stored, "123456") {
		t.Fatalf("stored code leaked or invalid: %q %v", stored, err)
	}
	for _, tc := range []struct {
		scope  string
		target string
		op     int64
		want   bool
	}{
		{codeScopeBind, "13800138000", 42, true},
		{codeScopeBusiness, "13800138000", 42, false},
		{codeScopeTest, "13800138000", 42, false},
		{codeScopeBind, "13900139000", 42, false},
		{codeScopeBind, "13800138000", 43, false},
	} {
		if got := verifyCodeDigest(ctx, stored, "123456", tc.scope, tc.target, tc.op); got != tc.want {
			t.Fatalf("scope=%s target=%s op=%d got=%v want=%v", tc.scope, tc.target, tc.op, got, tc.want)
		}
	}
	if verifyCodeDigest(ctx, "123456", "123456", codeScopeBusiness, "", 0) {
		t.Fatal("legacy plaintext code must be rejected")
	}
}

func TestCodeDigestRequiresServerSecret(t *testing.T) {
	old := token.GetConfig()
	t.Cleanup(func() { token.SetConfig(old) })
	token.SetConfig(nil)
	if _, err := hashCode(context.Background(), "1", "salt", codeScopeBusiness, "", 0); err == nil {
		t.Fatal("missing server secret must fail")
	}
}

func TestRedactCodeInContent(t *testing.T) {
	got := redactCodeInContent("code: 123456 / 123456", "123456")
	if strings.Contains(got, "123456") || strings.Count(got, "******") != 2 {
		t.Fatalf("redaction failed: %q", got)
	}
}
