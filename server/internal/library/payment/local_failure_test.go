package payment

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gogf/gf/v2/errors/gerror"
)

func TestIsLocalCreateFailure(t *testing.T) {
	unknown := gerror.New("context deadline exceeded")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "wrapped local marker", err: fmt.Errorf("wrap: %w", &LocalCreateFailure{Err: errors.New("anything")}), want: true},
		{name: "unsupported request", err: &UnsupportedPayRequest{Reason: "unsupported"}, want: true},
		{name: "network timeout is not local", err: unknown, want: false},
		{name: "text lookalike is not local", err: gerror.New("暂不支持的支付方式"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsLocalCreateFailure(tt.err); got != tt.want {
				t.Fatalf("IsLocalCreateFailure(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestIsSupportedTradeType(t *testing.T) {
	tests := []struct {
		payType, tradeType string
		want               bool
	}{
		{"alipay", "web", true},
		{"alipay", "app", false},
		{"wxpay", "mp", true},
		{"wxpay", "pos", false},
		{"qqpay", "qqweb", true},
		{"qqpay", "scan", false},
		{"bad", "web", false},
	}
	for _, tt := range tests {
		if got := IsSupportedTradeType(tt.payType, tt.tradeType); got != tt.want {
			t.Fatalf("IsSupportedTradeType(%q,%q) = %v, want %v", tt.payType, tt.tradeType, got, tt.want)
		}
	}
}
