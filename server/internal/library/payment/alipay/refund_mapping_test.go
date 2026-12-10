package alipay

import (
	"strings"
	"testing"

	"github.com/go-pay/gopay/alipay"
)

func TestCheckRefundResponse(t *testing.T) {
	tests := []struct {
		name      string
		refund    *alipay.TradeRefundResponse
		wantError bool
	}{
		{
			name: "fund change accepted",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{
					ErrorResponse: alipay.ErrorResponse{Code: "10000"},
					FundChange:    "Y",
				},
			},
		},
		{
			name: "missing result code",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{FundChange: "Y"},
			},
			wantError: true,
		},
		{
			name:      "nil response",
			refund:    nil,
			wantError: true,
		},
		{
			name:      "nil nested response",
			refund:    &alipay.TradeRefundResponse{},
			wantError: true,
		},
		{
			name: "business error",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{
					ErrorResponse: alipay.ErrorResponse{
						Code:    "40004",
						SubCode: "ACQ.TRADE_NOT_EXIST",
						SubMsg:  "trade not exist",
					},
					FundChange: "N",
				},
			},
			wantError: true,
		},
		{
			name: "fund change N is not a definitive refusal",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{
					ErrorResponse: alipay.ErrorResponse{Code: "10000"},
					FundChange:    "N",
				},
			},
			wantError: true,
		},
		{
			name: "missing fund change",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{
					ErrorResponse: alipay.ErrorResponse{Code: "10000"},
				},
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
