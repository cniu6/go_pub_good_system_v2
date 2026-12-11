package qqpay

import (
	"testing"

	"github.com/gogf/gf/v2/os/gctx"
	"hotgo/internal/model/input/payin"
)

func TestRefundIsDefinitivelyRejectedBeforeRequest(t *testing.T) {
	res, err := New(nil).Refund(gctx.New(), payin.RefundInp{})
	if err == nil {
		t.Fatal("expected unsupported provider error")
	}
	if res == nil || !res.Rejected {
		t.Fatalf("pre-request refusal must report Rejected=true, got %+v", res)
	}
}
