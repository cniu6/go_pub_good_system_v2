package alipay

import (
	"strings"
	"testing"

	"github.com/go-pay/gopay/alipay"
)

func TestCheckRefundResponse(t *testing.T) {
	tests := []struct {
		name         string
		refund       *alipay.TradeRefundResponse
		wantError    bool
		wantRejected bool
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
			name: "definitive trade-not-exist rejection",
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
			wantError:    true,
			wantRejected: true,
		},
		{
			name: "unclassified business error remains ambiguous",
			refund: &alipay.TradeRefundResponse{
				Response: &alipay.TradeRefund{
					ErrorResponse: alipay.ErrorResponse{
						Code: "40004", SubCode: "ACQ.SYSTEM_ERROR", SubMsg: "temporary failure",
					},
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
			rejected, err := checkRefundResponse(tt.refund)
			if (err != nil) != tt.wantError {
				t.Fatalf("checkRefundResponse() error = %v, wantError = %v", err, tt.wantError)
			}
			if rejected != tt.wantRejected {
				t.Fatalf("checkRefundResponse() rejected = %v, want %v", rejected, tt.wantRejected)
			}
			if tt.wantError && !tt.wantRejected && !strings.Contains(err.Error(), "核对支付平台") {
				t.Fatalf("ambiguous response must require reconciliation, got: %v", err)
			}
			if tt.wantRejected && strings.Contains(err.Error(), "核对支付平台") {
				t.Fatalf("definitive rejection should not be classified as unknown: %v", err)
			}
		})
	}
}
