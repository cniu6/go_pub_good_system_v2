package admin

import (
	"testing"

	"hotgo/internal/consts"
)

func TestIsReconcilePending(t *testing.T) {
	cases := []struct {
		name               string
		orderStatus, payStatus int
		want               bool
	}{
		{"paid but order not credited", consts.OrderStatusNotPay, consts.PayStatusOk, true},
		{"waiting payment", consts.OrderStatusNotPay, consts.PayStatusWait, false},
		{"already credited", consts.OrderStatusDone, consts.PayStatusOk, false},
		{"refund requested", consts.OrderStatusReturnRequest, consts.PayStatusOk, false},
		{"closed with stale paid log", consts.OrderStatusClose, consts.PayStatusOk, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isReconcilePending(tc.orderStatus, tc.payStatus); got != tc.want {
				t.Fatalf("isReconcilePending(%d,%d) = %v, want %v", tc.orderStatus, tc.payStatus, got, tc.want)
			}
		})
	}
}
