package crons

import (
	"strings"
	"testing"

	"hotgo/internal/model/input/adminin"
)

func TestReconcileAlertMessageIsBoundedAndContainsLocators(t *testing.T) {
	list := make([]*adminin.OrderReconcilePendingModel, 0, 12)
	for i := 0; i < 12; i++ {
		list = append(list, &adminin.OrderReconcilePendingModel{
			Id: int64(i + 1), OrderSn: "HG@ORDER", Money: 100, ActualAmount: 80, OutTradeNo: "OUT-1",
		})
	}
	msg := reconcileAlertMessage(list)
	if !strings.Contains(msg, "发现 12 笔") || !strings.Contains(msg, "orderSn=HG@ORDER") || !strings.Contains(msg, "等12笔") {
		t.Fatalf("unexpected alert message: %s", msg)
	}
	if strings.Count(msg, "orderSn=") != 10 {
		t.Fatalf("alert message should list at most 10 orders, got %d", strings.Count(msg, "orderSn="))
	}
}
