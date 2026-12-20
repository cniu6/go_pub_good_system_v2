package pay

import (
	"testing"

	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
)

func TestNotifiedAmountsMatchBuyerPaidAndRefundableSeparately(t *testing.T) {
	refundable := 80.0
	data := &payin.NotifyModel{
		ActualAmount: 100, RefundableAmount: refundable, HasRefundableAmount: true,
	}

	tests := []struct {
		name string
		pay  *entity.PayLog
		want bool
	}{
		{
			name: "new separated record",
			pay:  &entity.PayLog{ActualAmount: 100, RefundableAmount: &refundable},
			want: true,
		},
		{
			name: "legacy record stored the smaller refund amount in actual",
			pay:  &entity.PayLog{ActualAmount: 80},
			want: true,
		},
		{
			name: "unrelated actual amount mismatch",
			pay:  &entity.PayLog{ActualAmount: 70},
			want: false,
		},
		{
			name: "refund amount changed",
			pay:  &entity.PayLog{ActualAmount: 100, RefundableAmount: floatPointer(75)},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := notifiedAmountsMatch(tc.pay, data); got != tc.want {
				t.Fatalf("notifiedAmountsMatch() = %v, want %v", got, tc.want)
			}
		})
	}
	if notifiedAmountsMatch(&entity.PayLog{ActualAmount: 80}, &payin.NotifyModel{ActualAmount: 100}) {
		t.Fatal("legacy amount mismatch without channel-refundable evidence must stay pending for manual review")
	}
}

func floatPointer(value float64) *float64 { return &value }
