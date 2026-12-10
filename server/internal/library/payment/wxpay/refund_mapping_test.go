package wxpay

import (
	"strings"
	"testing"

	"github.com/go-pay/gopay/wechat/v3"
)

func TestCheckRefundResponse(t *testing.T) {
	tests := []struct {
		name      string
		refund    *wechat.RefundRsp
		wantError bool
	}{
		{
			name: "success accepted",
			refund: &wechat.RefundRsp{
				Code:     wechat.Success,
				Response: &wechat.RefundOrderResponse{Status: "SUCCESS"},
			},
		},
		{
			name: "processing must not finalize or compensate",
			refund: &wechat.RefundRsp{
				Code:     wechat.Success,
				Response: &wechat.RefundOrderResponse{Status: "PROCESSING"},
			},
			wantError: true,
		},
		{
			name:      "nil response",
			refund:    nil,
			wantError: true,
		},
		{
			name: "non-success SDK code",
			refund: &wechat.RefundRsp{
				Code:  400,
				Error: `{"code":"PARAM_ERROR"}`,
				Response: &wechat.RefundOrderResponse{
					Status: "SUCCESS",
				},
			},
			wantError: true,
		},
		{
			name: "SDK error text",
			refund: &wechat.RefundRsp{
				Code:  wechat.Success,
				Error: `{"code":"SYSTEM_ERROR"}`,
				Response: &wechat.RefundOrderResponse{
					Status: "SUCCESS",
				},
			},
			wantError: true,
		},
		{
			name: "parsed business error",
			refund: &wechat.RefundRsp{
				Code: wechat.Success,
				ErrResponse: wechat.ErrResponse{
					Code:    "PARAM_ERROR",
					Message: "invalid parameter",
				},
				Response: &wechat.RefundOrderResponse{Status: "SUCCESS"},
			},
			wantError: true,
		},
		{
			name:      "nil nested response",
			refund:    &wechat.RefundRsp{Code: wechat.Success},
			wantError: true,
		},
		{
			name: "ambiguous status",
			refund: &wechat.RefundRsp{
				Code:     wechat.Success,
				Response: &wechat.RefundOrderResponse{Status: "CLOSED"},
			},
			wantError: true,
		},
		{
			name: "empty status",
			refund: &wechat.RefundRsp{
				Code:     wechat.Success,
				Response: &wechat.RefundOrderResponse{},
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRefundResponse(tt.refund)
			if (err != nil) != tt.wantError {
				t.Fatalf("checkRefundResponse() error = %v, wantError = %v", err, tt.wantError)
			}
			if tt.wantError && !strings.Contains(err.Error(), "核对支付平台") {
				t.Fatalf("ambiguous response must require reconciliation, got: %v", err)
			}
		})
	}
}
