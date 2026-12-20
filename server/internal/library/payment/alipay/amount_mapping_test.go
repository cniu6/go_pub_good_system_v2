package alipay

import "testing"

func TestMapNotifyAmounts(t *testing.T) {
	tests := []struct {
		name           string
		req            *NotifyRequest
		wantActual     float64
		wantRefundable float64
		wantHas        bool
	}{
		{
			name:           "buyer paid and merchant receipt differ",
			req:            &NotifyRequest{TotalAmount: "100", BuyerPayAmount: "100", ReceiptAmount: "80"},
			wantActual:     100,
			wantRefundable: 80,
			wantHas:        true,
		},
		{
			name:           "explicit zero receipt is not missing",
			req:            &NotifyRequest{TotalAmount: "100", BuyerPayAmount: "100", ReceiptAmount: "0.00"},
			wantActual:     100,
			wantRefundable: 0,
			wantHas:        true,
		},
		{
			name:           "missing receipt amount never assumes full refund",
			req:            &NotifyRequest{TotalAmount: "100", BuyerPayAmount: "100"},
			wantActual:     100,
			wantRefundable: 0,
			wantHas:        false,
		},
		{
			name:           "missing buyer-paid amount stays zero instead of order total",
			req:            &NotifyRequest{TotalAmount: "100", ReceiptAmount: "80"},
			wantActual:     0,
			wantRefundable: 80,
			wantHas:        true,
		},
		{
			name: "explicit zero buyer-paid amount is allowed",
			req:  &NotifyRequest{TotalAmount: "100", BuyerPayAmount: "0.00"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapNotifyAmounts(tt.req)
			if got.ActualAmount != tt.wantActual || got.RefundableAmount != tt.wantRefundable || got.HasRefundableAmount != tt.wantHas {
				t.Fatalf("actual=%v refundable=%v has=%v, want %v/%v/%v",
					got.ActualAmount, got.RefundableAmount, got.HasRefundableAmount,
					tt.wantActual, tt.wantRefundable, tt.wantHas)
			}
		})
	}
}
