package sys

import (
	"context"
	"strings"
	"testing"

	"hotgo/internal/model/input/sysin"
)

func TestSendBindSmsFilter(t *testing.T) {
	in := &sysin.SendBindSmsInp{Mobile: " 13800138000 "}
	if err := in.Filter(context.Background()); err != nil || in.Mobile != "13800138000" {
		t.Fatalf("valid mobile filter: %q %v", in.Mobile, err)
	}
	for _, value := range []string{"", "123", "abc"} {
		if err := (&sysin.SendBindSmsInp{Mobile: value}).Filter(context.Background()); err == nil {
			t.Fatalf("invalid mobile %q must be rejected", value)
		}
	}
}

func TestSendBindEmsFilter(t *testing.T) {
	in := &sysin.SendBindEmsInp{Email: " test@example.com "}
	if err := in.Filter(context.Background()); err != nil || in.Email != "test@example.com" {
		t.Fatalf("valid email filter: %q %v", in.Email, err)
	}
	for _, value := range []string{"", "bad", "a@b"} {
		if err := (&sysin.SendBindEmsInp{Email: value}).Filter(context.Background()); err == nil {
			t.Fatalf("invalid email %q must be rejected", value)
		}
	}
}

func TestLikeEscapersHandleWildcardAndEscapeChars(t *testing.T) {
	if got := serveLogLikeKeyword("50%_x!y"); !strings.Contains(got, "50!%!_x!!y") {
		t.Fatalf("serve log like keyword = %q", got)
	}
}
