//go:build integration

package pay

import (
	"math"
	"strings"
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/payment"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"
)

// setPayForReconcile 将 fixture 支付记录调整到“渠道已支付、实付给定值、交易号唯一”的状态。
func setPayForReconcile(t *testing.T, f *payFixture, actual float64, txn string) {
	t.Helper()
	if _, err := f.db.Exec(f.ctx,
		"UPDATE hg_pay_log SET pay_status = ?, actual_amount = ?, transaction_id = ? WHERE id = ?",
		consts.PayStatusOk, actual, txn, f.payID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID); err != nil {
		t.Fatal(err)
	}
}

// TestPayIntegrationReconcileNotifyCreditsOnlyOnce 已支付未入账订单可通过管理端补跑一次且幂等。
func TestPayIntegrationReconcileNotifyCreditsOnlyOnce(t *testing.T) {
	f := newPayFixture(t)
	setPayForReconcile(t, f, 100, "RECON-"+f.tag)

	if err := service.AdminOrder().ReconcileNotify(f.ctx, &adminin.OrderReconcileNotifyInp{Id: f.orderID}); err != nil {
		t.Fatalf("reconcile notify: %v", err)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusDone {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusDone)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100", got)
	}
	count, err := dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil || count != 1 {
		t.Fatalf("credits ledger rows = %d err=%v, want 1", count, err)
	}

	// 重复补跑以及同交易号回调都不得再次入账。
	if err := service.AdminOrder().ReconcileNotify(f.ctx, &adminin.OrderReconcileNotifyInp{Id: f.orderID}); err != nil {
		t.Fatalf("duplicate reconcile: %v", err)
	}
	var pay *entity.PayLog
	if err := dao.PayLog.Ctx(f.ctx).WherePri(f.payID).Scan(&pay); err != nil || pay == nil {
		t.Fatalf("read pay log: %+v err=%v", pay, err)
	}
	if err := service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay}); err != nil {
		t.Fatalf("duplicate pay notify: %v", err)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance after duplicates = %v, want 100", got)
	}
	count, err = dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil || count != 1 {
		t.Fatalf("credits ledger rows after duplicates = %d err=%v, want 1", count, err)
	}
}

// TestPayIntegrationReconcileNotifyRequiresPaidLog 未支付或实付不足时补跑必须失败并保留待核对。
func TestPayIntegrationReconcileNotifyRequiresPaidLog(t *testing.T) {
	f := newPayFixture(t)
	// 订单待付款且支付日志明确未支付：没有可补跑的已验签记录，必须失败且不入账。
	f.setOrderStatus(t, consts.OrderStatusNotPay)
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET pay_status = ? WHERE id = ?", consts.PayStatusWait, f.payID); err != nil {
		t.Fatal(err)
	}
	err := service.AdminOrder().ReconcileNotify(f.ctx, &adminin.OrderReconcileNotifyInp{Id: f.orderID})
	if err == nil {
		t.Fatal("unpaid log must not be reconciled")
	}
	if got := f.orderStatus(t); got != consts.OrderStatusNotPay {
		t.Fatalf("order status = %d, want not-pay after rejection", got)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0", got)
	}

	// 实付不足且支付日志已标记已支付：不得入账，订单保留待付款可见。
	setPayForReconcile(t, f, 80, "DISCOUNT-"+f.tag)
	err = service.AdminOrder().ReconcileNotify(f.ctx, &adminin.OrderReconcileNotifyInp{Id: f.orderID})
	if err == nil || !strings.Contains(err.Error(), "未达到入账条件") {
		t.Fatalf("discounted reconcile err = %v", err)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusNotPay {
		t.Fatalf("order status = %d, want not-pay after rejection", got)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0 after rejected reconcile", got)
	}
}

// TestPayIntegrationRefundUsesActualAmount 折扣订单退款上限为实付金额，且扣除已成功退款。
func TestPayIntegrationRefundUsesActualAmount(t *testing.T) {
	f := newPayFixture(t)
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET actual_amount = 80 WHERE id = ?", f.payID); err != nil {
		t.Fatal(err)
	}

	over := &payProviderOutcome{model: &payin.RefundModel{}}
	res, err := NewPayRefund().refund(f.ctx, &payin.PayRefundInp{
		OrderSn: f.orderSn, RefundMoney: 100, Reason: "支付回归", Remark: f.tag,
	}, func(...string) payment.PayClient { return &testPayClient{outcome: over} })
	if err == nil || res != nil && res.PayRefund.Id > 0 {
		t.Fatalf("refund above actual amount must fail: res=%+v err=%v", res, err)
	}
	if over.refundCalls() != 0 {
		t.Fatalf("provider calls = %d, want 0", over.refundCalls())
	}

	ok := &payProviderOutcome{model: &payin.RefundModel{}}
	res, err = NewPayRefund().refund(f.ctx, &payin.PayRefundInp{
		OrderSn: f.orderSn, RefundMoney: 80, Reason: "支付回归", Remark: f.tag,
	}, func(...string) payment.PayClient { return &testPayClient{outcome: ok} })
	if err != nil || res == nil || res.Rejected {
		t.Fatalf("refund up to actual amount: res=%+v err=%v", res, err)
	}
	if ok.refundCalls() != 1 {
		t.Fatalf("provider calls = %d, want 1", ok.refundCalls())
	}

	// 已成功退款后再次请求不得超出剩余可退金额，也不得再次触碰渠道。
	again := &payProviderOutcome{model: &payin.RefundModel{}}
	_, err = NewPayRefund().refund(f.ctx, &payin.PayRefundInp{
		OrderSn: f.orderSn, RefundMoney: 1, Reason: "支付回归", Remark: f.tag,
	}, func(...string) payment.PayClient { return &testPayClient{outcome: again} })
	if err == nil {
		t.Fatal("refund after full actual refund must fail")
	}
	if again.refundCalls() != 0 {
		t.Fatalf("provider calls after completed refund = %d, want 0", again.refundCalls())
	}
}

// TestPayIntegrationCreateFailureCleansOnlyUnsentPayment 本地确定性失败按单号+状态有条件清理，且校验影响行数。
func TestPayIntegrationCreateFailureCleansOnlyUnsentPayment(t *testing.T) {
	f := newPayFixture(t)
	f.setOrderStatus(t, consts.OrderStatusNotPay)
	if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_pay_log WHERE order_sn = ?", f.orderSn); err != nil {
		t.Fatal(err)
	}

	data := &entity.PayLog{
		MemberId: f.memberID, AppId: consts.AppAdmin, OrderSn: f.orderSn,
		OrderGroup: consts.OrderGroupAdminOrder, Subject: f.tag,
		OutTradeNo: "CREATE-FAIL-" + f.tag, PayType: consts.PayTypeAliPay,
		PayAmount: 100, PayStatus: consts.PayStatusWait, IsRefund: consts.RefundStatusNo,
		Status: consts.StatusEnabled,
	}
	if err := NewPay().recordPayment(f.ctx, data); err != nil {
		t.Fatalf("record payment: %v", err)
	}
	if data.Id <= 0 {
		t.Fatal("recordPayment must populate the real pay log id")
	}

	// 模拟渠道已写入交易号：即使错误被标记为本地失败，也不能清理。
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET transaction_id = ? WHERE id = ?", "TX-"+f.tag, data.Id); err != nil {
		t.Fatal(err)
	}
	if err := NewPay().clearUnsentPayment(f.ctx, data); err == nil {
		t.Fatal("payment with channel transaction must not be cleaned")
	}
	if got := f.payLogCount(t, f.orderSn); got != 1 {
		t.Fatalf("pay log count = %d, want 1", got)
	}

	// 恢复为未发出渠道请求的占位，清理应精确删除且影响行数为 1。
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET transaction_id = '' WHERE id = ?", data.Id); err != nil {
		t.Fatal(err)
	}
	if err := NewPay().clearUnsentPayment(f.ctx, data); err != nil {
		t.Fatalf("clear unsent payment: %v", err)
	}
	if got := f.payLogCount(t, f.orderSn); got != 0 {
		t.Fatalf("pay log count after cleanup = %d, want 0", got)
	}
	// 重复清理不得误删其它记录；影响行数不为 1 时必须报待核对错误。
	if err := NewPay().clearUnsentPayment(f.ctx, data); err == nil {
		t.Fatal("repeated cleanup must report a non-single affected row")
	}
	if got := f.payLogCount(t, f.orderSn); got != 0 {
		t.Fatalf("pay log count after repeated cleanup = %d, want 0", got)
	}
}

// TestPayIntegrationDiscountedRefundRequiresManualReview 历史折扣单入账100/渠道实付80时禁止自动退款改钱。
func TestPayIntegrationDiscountedRefundRequiresManualReview(t *testing.T) {
	f := newPayFixture(t)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET actual_amount = 80 WHERE id = ?", f.payID); err != nil {
		t.Fatal(err)
	}
	f.seedCreditLedger(t, 100)

	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	err := f.acceptRefund(t, outcome)
	if err == nil || !strings.Contains(err.Error(), "人工核对") {
		t.Fatalf("discounted refund must require manual review, err=%v", err)
	}
	if outcome.refundCalls() != 0 {
		t.Fatalf("provider calls = %d, want 0", outcome.refundCalls())
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100 unchanged", got)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturnRequest {
		t.Fatalf("order status = %d, want return-request", got)
	}
}

// TestPayIntegrationRepeatedRefundCallbackDoesNotRecredit 已退款后重复支付回调不得再次入账。
func TestPayIntegrationRepeatedRefundCallbackDoesNotRecredit(t *testing.T) {
	f := newPayFixture(t)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	f.seedCreditLedger(t, 100)
	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	if err := f.acceptRefund(t, outcome); err != nil {
		t.Fatalf("first refund: %v", err)
	}

	pay := f.payLog(t)
	if err := service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay}); err == nil {
		t.Fatal("pay callback after refund must not re-credit")
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0 after refund", got)
	}
}

// TestPayIntegrationDiscountedRejectionStaysVisibleCallback 折扣实付重复回调不得补款，订单保持待核对。
func TestPayIntegrationDiscountedRejectionStaysVisibleCallback(t *testing.T) {
	f := newPayFixture(t)
	setPayForReconcile(t, f, 80, "CB-DISCOUNT-"+f.tag)
	pay := &entity.PayLog{
		OrderSn: f.orderSn, OutTradeNo: f.outSn, AppId: consts.AppAdmin,
		OrderGroup: consts.OrderGroupAdminOrder, MemberId: f.memberID,
		ActualAmount: 80, Subject: "支付回归", TransactionId: "CB-DISCOUNT-" + f.tag,
	}
	if err := service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay}); err == nil {
		t.Fatal("callback with discounted actual amount must be rejected")
	}
	if got := f.orderStatus(t); got != consts.OrderStatusNotPay {
		t.Fatalf("order status = %d, want not-pay", got)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0", got)
	}
}
