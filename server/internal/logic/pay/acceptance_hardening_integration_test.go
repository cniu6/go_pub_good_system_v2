//go:build integration

package pay

import (
	"math"
	"sync"
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/payment"
	"hotgo/internal/library/payment/alipay"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"

	"github.com/gogf/gf/v2/os/gtime"
)

// applyNotification 的回调注册表由应用启动流程注册；测试内只注册一次，
// 避免 payment.RegisterNotifyCall 对同一分组的重复注册保护被触发。
var registerAdminOrderPayNotifyOnce sync.Once

func registerAdminOrderPayNotifyForTest() {
	registerAdminOrderPayNotifyOnce.Do(func() {
		payment.RegisterNotifyCall(consts.OrderGroupAdminOrder, service.AdminOrder().PayNotify)
	})
}

func (f *payFixture) orderView(t *testing.T) *adminin.OrderViewModel {
	t.Helper()
	view, err := service.AdminOrder().View(f.ctx, &adminin.OrderViewInp{Id: f.orderID})
	if err != nil || view == nil {
		t.Fatalf("read order view: %+v err=%v", view, err)
	}
	return view
}

func (f *payFixture) payLogCount(t *testing.T, orderSn string) int {
	t.Helper()
	count, err := dao.PayLog.Ctx(f.ctx).Where(dao.PayLog.Columns().OrderSn, orderSn).Count()
	if err != nil {
		t.Fatal(err)
	}
	return count
}

// TestPayAcceptanceSettledOrderCannotBeReopened 已完成订单仅允许后台说明性字段编辑，
// 通用编辑与状态接口、退款受理均不得改变财务状态。
func TestPayAcceptanceSettledOrderCannotBeReopened(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	original := f.orderView(t)

	err := service.AdminOrder().Edit(f.ctx, &adminin.OrderEditInp{AdminOrder: entity.AdminOrder{
		Id:     f.orderID,
		Remark: f.tag + "-metadata", RefundReason: f.tag + "-refund", RejectRefundReason: f.tag + "-reject",
	}})
	if err != nil {
		t.Fatalf("settled order metadata edit: %v", err)
	}
	view := f.orderView(t)
	if view.Money != original.Money || view.Status != original.Status || view.MemberId != original.MemberId || view.OrderSn != original.OrderSn {
		t.Fatalf("metadata edit changed financial fields: %+v", view)
	}
	if view.Remark != f.tag+"-metadata" || view.RefundReason != f.tag+"-refund" || view.RejectRefundReason != f.tag+"-reject" {
		t.Fatalf("metadata edit did not persist descriptive fields: %+v", view)
	}

	err = service.AdminOrder().Edit(f.ctx, &adminin.OrderEditInp{AdminOrder: entity.AdminOrder{
		Id: f.orderID, Status: consts.OrderStatusNotPay, Money: 1,
	}})
	if err == nil {
		t.Fatal("general edit must not reopen a settled order")
	}
	if got := f.orderView(t); got.Money != original.Money || got.Status != original.Status {
		t.Fatalf("failed general edit changed order: %+v", got)
	}

	err = service.AdminOrder().Status(f.ctx, &adminin.OrderStatusInp{Id: f.orderID, Status: consts.OrderStatusNotPay})
	if err == nil {
		t.Fatal("general status must not reopen a settled order")
	}
	if got := f.orderStatus(t); got != original.Status {
		t.Fatalf("order status changed to %d after failed status call", got)
	}

	err = service.AdminOrder().AcceptRefund(f.ctx, &adminin.OrderAcceptRefundInp{
		Id: f.orderID, Status: consts.OrderStatusReturned, Remark: f.tag,
	})
	if err == nil {
		t.Fatal("refund review must reject a settled order")
	}
	if got := f.orderStatus(t); got != original.Status {
		t.Fatalf("order status changed to %d after unrelated refund review", got)
	}
}

// TestPayAcceptanceDraftEditCloseAndAuthorizedNumber 未出支付单的待付款订单可调金额或关闭，
// 新建订单号必须由服务端生成。
func TestPayAcceptanceDraftEditCloseAndAuthorizedNumber(t *testing.T) {
	f := newPayFixture(t)
	clientOrderSn := "CLIENT-SUPPLIED-" + f.tag
	if err := service.AdminOrder().Edit(f.ctx, &adminin.OrderEditInp{AdminOrder: entity.AdminOrder{
		MemberId: f.memberID, OrderType: consts.OrderTypeBalance, Money: 100,
		OrderSn: clientOrderSn, Remark: f.tag + "-created",
	}}); err != nil {
		t.Fatalf("create server-numbered draft: %v", err)
	}
	var draft *entity.AdminOrder
	if err := dao.AdminOrder.Ctx(f.ctx).Where(dao.AdminOrder.Columns().MemberId, f.memberID).
		Where(dao.AdminOrder.Columns().Remark, f.tag+"-created").Scan(&draft); err != nil || draft == nil || draft.Id <= 0 {
		t.Fatalf("read created draft: %+v err=%v", draft, err)
	}
	t.Cleanup(func() {
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_pay_log WHERE order_sn = ?", draft.OrderSn); err != nil {
			t.Errorf("cleanup generated draft pay logs: %v", err)
		}
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_admin_order WHERE id = ?", draft.Id); err != nil {
			t.Errorf("cleanup generated draft: %v", err)
		}
	})
	if draft.OrderSn == "" || draft.OrderSn == clientOrderSn || draft.OrderSn == f.orderSn {
		t.Fatalf("draft must use a server-generated number, got %q", draft.OrderSn)
	}
	if draft.Money != 100 || draft.Status != consts.OrderStatusNotPay || draft.MemberId != f.memberID {
		t.Fatalf("generated draft fields invalid: %+v", draft)
	}
	count, err := dao.AdminOrder.Ctx(f.ctx).Where(dao.AdminOrder.Columns().OrderSn, clientOrderSn).Count()
	if err != nil || count != 0 {
		t.Fatalf("client-supplied order number was used: count=%d err=%v", count, err)
	}

	// 未出单草稿可以调金额，并可独立调用状态接口关闭。
	if err := service.AdminOrder().Edit(f.ctx, &adminin.OrderEditInp{AdminOrder: entity.AdminOrder{
		Id: draft.Id, Money: 12.29, Remark: f.tag + "-adjusted",
	}}); err != nil {
		t.Fatalf("adjust unbilled generated draft: %v", err)
	}
	if err := service.AdminOrder().Status(f.ctx, &adminin.OrderStatusInp{Id: draft.Id, Status: consts.OrderStatusClose}); err != nil {
		t.Fatalf("close unbilled generated draft: %v", err)
	}
	var closed *entity.AdminOrder
	if err := dao.AdminOrder.Ctx(f.ctx).WherePri(draft.Id).Scan(&closed); err != nil || closed == nil {
		t.Fatalf("read closed generated draft: %+v err=%v", closed, err)
	}
	if closed.Status != consts.OrderStatusClose {
		t.Fatalf("draft close status = %d", closed.Status)
	}
	if closed.Money != 12.29 || closed.OrderSn != draft.OrderSn || closed.Remark != f.tag+"-adjusted" {
		t.Fatalf("draft close changed financial fields: %+v", closed)
	}
}

// TestPayAcceptanceRecordPaymentFreezesDraft 同一事务内校验收款人和金额并落支付单，
// 已冻结草稿不能再改金额或关闭。
func TestPayAcceptanceRecordPaymentFreezesDraft(t *testing.T) {
	f := newPayFixture(t)
	f.setOrderStatus(t, consts.OrderStatusNotPay)

	base := func() *entity.PayLog {
		return &entity.PayLog{
			MemberId: f.memberID, AppId: consts.AppAdmin, AddonsName: "", OrderSn: f.orderSn,
			OrderGroup: consts.OrderGroupAdminOrder, Subject: f.tag, OutTradeNo: "PAYACC-FIXTURE-" + f.tag,
			PayType: consts.PayTypeAliPay, PayAmount: 100, ActualAmount: 0,
			PayStatus: consts.PayStatusWait, IsRefund: consts.RefundStatusNo,
			TradeType: consts.TradeTypeAliScan, Status: consts.StatusEnabled,
		}
	}

	closedOrderSn := f.orderSn + "-CLOSED"
	if _, err := f.db.Exec(f.ctx, `INSERT INTO hg_admin_order
		(member_id, order_type, product_id, order_sn, money, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,NOW(),NOW())`,
		f.memberID, consts.OrderTypeBalance, 0, closedOrderSn, 100, consts.OrderStatusClose); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_pay_log WHERE order_sn = ?", closedOrderSn); err != nil {
			t.Errorf("cleanup closed-order pay log: %v", err)
		}
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_admin_order WHERE order_sn = ?", closedOrderSn); err != nil {
			t.Errorf("cleanup closed order: %v", err)
		}
	})
	if err := NewPay().recordPayment(f.ctx, &entity.PayLog{
		MemberId: f.memberID, OrderSn: closedOrderSn, OrderGroup: consts.OrderGroupAdminOrder,
		PayAmount: 100, OutTradeNo: closedOrderSn + "-OUT", PayType: consts.PayTypeAliPay, Status: 1,
	}); err == nil {
		t.Fatal("recordPayment must reject a closed draft")
	}
	if got := f.payLogCount(t, closedOrderSn); got != 0 {
		t.Fatalf("closed draft received %d payment logs", got)
	}

	valid := base()
	valid.OutTradeNo = "PAYACC-VALID-" + f.tag
	if err := NewPay().recordPayment(f.ctx, valid); err == nil {
		t.Fatal("duplicate payment for an existing draft must be rejected")
	}
	if got := f.payLogCount(t, f.orderSn); got != 1 {
		t.Fatalf("payment logs after duplicate = %d, want 1", got)
	}

	freezeOrderSn := f.orderSn + "-FREEZE"
	if _, err := f.db.Exec(f.ctx, `INSERT INTO hg_admin_order
		(member_id, order_type, product_id, order_sn, money, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,NOW(),NOW())`,
		f.memberID, consts.OrderTypeBalance, 0, freezeOrderSn, 100, consts.OrderStatusNotPay); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_pay_log WHERE order_sn = ?", freezeOrderSn); err != nil {
			t.Errorf("cleanup frozen draft pay log: %v", err)
		}
		if _, err := f.db.Exec(f.ctx, "DELETE FROM hg_admin_order WHERE order_sn = ?", freezeOrderSn); err != nil {
			t.Errorf("cleanup frozen draft: %v", err)
		}
	})
	var freezeOrder *entity.AdminOrder
	if err := dao.AdminOrder.Ctx(f.ctx).Where(dao.AdminOrder.Columns().OrderSn, freezeOrderSn).Scan(&freezeOrder); err != nil || freezeOrder == nil {
		t.Fatalf("read freeze draft: %+v err=%v", freezeOrder, err)
	}
	freezePay := &entity.PayLog{
		MemberId: f.memberID, AppId: consts.AppAdmin, OrderSn: freezeOrderSn,
		OrderGroup: consts.OrderGroupAdminOrder, Subject: f.tag, OutTradeNo: "PAYACC-FREEZE-" + f.tag,
		PayType: consts.PayTypeAliPay, PayAmount: 100, PayStatus: consts.PayStatusWait,
		IsRefund: consts.RefundStatusNo, Status: consts.StatusEnabled,
	}
	// 使用尚无支付记录的订单，确保拒绝确实来自归属/金额校验，而不是重复单检查。
	staleOwner, staleAmount := *freezePay, *freezePay
	staleOwner.MemberId++
	staleAmount.PayAmount++
	for _, stale := range []*entity.PayLog{&staleOwner, &staleAmount} {
		if err := NewPay().recordPayment(f.ctx, stale); err == nil || f.payLogCount(t, freezeOrderSn) != 0 {
			t.Fatal("stale draft details created a payment record")
		}
	}
	if err := NewPay().recordPayment(f.ctx, freezePay); err != nil {
		t.Fatalf("freeze valid draft: %v", err)
	}
	if got := f.payLogCount(t, freezeOrderSn); got != 1 {
		t.Fatalf("frozen draft has %d payment logs, want 1", got)
	}

	if err := service.AdminOrder().Edit(f.ctx, &adminin.OrderEditInp{AdminOrder: entity.AdminOrder{
		Id: freezeOrder.Id, Money: 88,
	}}); err == nil {
		t.Fatal("amount edit must be rejected after the draft is frozen")
	}
	if err := service.AdminOrder().Status(f.ctx, &adminin.OrderStatusInp{
		Id: freezeOrder.Id, Status: consts.OrderStatusClose,
	}); err == nil {
		t.Fatal("draft close must be rejected after a payment log exists")
	}
	var after *entity.AdminOrder
	if err := dao.AdminOrder.Ctx(f.ctx).WherePri(freezeOrder.Id).Scan(&after); err != nil || after == nil {
		t.Fatalf("read frozen draft: %+v err=%v", after, err)
	}
	if after.Money != 100 || after.Status != consts.OrderStatusNotPay {
		t.Fatalf("frozen draft changed: %+v", after)
	}
}

// TestPayAcceptanceRefundRequiresRealRecordedPayment 平台空结果不能完成退款或恢复余额；
// 支付日志实付为零时不能凭订单金额生成正额退款。
func TestPayAcceptanceRefundRequiresRealRecordedPayment(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	nilResult := &payProviderOutcome{}
	if err := f.acceptRefund(t, nilResult); err == nil {
		t.Fatal("nil provider result must not complete a refund")
	}
	if nilResult.refundCalls() != 1 {
		t.Fatalf("provider calls = %d, want 1", nilResult.refundCalls())
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusApply {
		t.Fatalf("pay refund status = %d, want %d", got, consts.RefundStatusApply)
	}
	if got := f.refundCount(t); got != 0 {
		t.Fatalf("nil provider result created %d refund records", got)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturning {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusReturning)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0; unknown provider result must not restore funds", got)
	}

	zero := newPayFixture(t)
	zero.seedCreditLedger(t, 100)
	if _, err := zero.db.Exec(zero.ctx, "UPDATE hg_pay_log SET actual_amount = 0 WHERE id = ?", zero.payID); err != nil {
		t.Fatal(err)
	}
	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	res, err := zero.refund(t, outcome)
	if err == nil || res != nil && res.PayRefund.Id > 0 {
		t.Fatalf("zero recorded payment must not refund: res=%+v err=%v", res, err)
	}
	if outcome.refundCalls() != 0 {
		t.Fatalf("provider calls = %d, want 0 for zero recorded payment", outcome.refundCalls())
	}
	if got := zero.refundCount(t); got != 0 {
		t.Fatalf("zero recorded payment created %d refund records", got)
	}
	if got := zero.payRefundStatus(t); got != consts.RefundStatusNo {
		t.Fatalf("zero recorded payment changed pay log to %d", got)
	}
}

// TestPayAcceptanceVerifiedNotifyIsIdempotent 使用验签后的 fixture 通知数据调用
// applyNotification；注册真实 AdminOrder.PayNotify 回调后重复通知只入账一次。
func TestPayAcceptanceVerifiedNotifyIsIdempotent(t *testing.T) {
	registerAdminOrderPayNotifyForTest()
	f := newPayFixture(t)
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET pay_status = ?, actual_amount = 0 WHERE id = ?", consts.PayStatusWait, f.payID); err != nil {
		t.Fatal(err)
	}

	const testAppID = "2021000000000000"
	cfg := &model.PayConfig{AliPayAppId: testAppID}
	previous := payment.GetConfig()
	payment.SetConfig(cfg)
	t.Cleanup(func() { payment.SetConfig(previous) })
	client := alipay.New(cfg)
	if _, err := f.db.Exec(f.ctx, "UPDATE hg_pay_log SET mch_id = ?, pay_type = ? WHERE id = ?", testAppID, consts.PayTypeAliPay, f.payID); err != nil {
		t.Fatal(err)
	}
	verified := &payin.NotifyModel{
		OutTradeNo: f.outSn, TransactionId: "ALIPAY-FIXTURE-" + f.tag, PayAt: gtime.Now(),
		ActualAmount: 100, AppId: testAppID, TotalAmount: 100,
	}
	call := func() {
		res, err := NewPay().applyNotification(f.ctx, &payin.PayNotifyInp{
			PayType: consts.PayTypeAliPay, ClientIP: "127.0.0.1",
		}, client, verified)
		if err != nil {
			t.Fatalf("verified applyNotification: res=%+v err=%v", res, err)
		}
		if res != nil && res.Code == "fail" {
			t.Fatalf("verified applyNotification returned failure response: %+v", res)
		}
	}
	call()
	call()

	if got := f.orderStatus(t); got != consts.OrderStatusDone {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusDone)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100 after duplicate notifications", got)
	}
	count, err := dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil || count != 1 {
		t.Fatalf("credits ledger rows = %d err=%v, want 1", count, err)
	}
	var log *entity.PayLog
	if err := dao.PayLog.Ctx(f.ctx).WherePri(f.payID).Scan(&log); err != nil || log == nil {
		t.Fatalf("read notified pay log: %+v err=%v", log, err)
	}
	if log.PayStatus != consts.PayStatusOk || math.Abs(log.ActualAmount-100) > 0.001 || log.TransactionId != verified.TransactionId || log.PayIp != "127.0.0.1" {
		t.Fatalf("pay log not updated from verified data: %+v", log)
	}
	if log.MemberId != f.memberID || log.OrderSn != f.orderSn || log.AppId != consts.AppAdmin || log.OrderGroup != consts.OrderGroupAdminOrder {
		t.Fatalf("pay log binding changed: %+v", log)
	}

	mismatch := *verified
	mismatch.TransactionId = verified.TransactionId + "-DIFFERENT"
	res, err := NewPay().applyNotification(f.ctx, &payin.PayNotifyInp{
		PayType: consts.PayTypeAliPay, ClientIP: "127.0.0.1",
	}, client, &mismatch)
	if err == nil || res != nil && res.Code != "fail" {
		t.Fatalf("mismatched verified data must fail: res=%+v err=%v", res, err)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v after mismatch", got)
	}
	count, err = dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil || count != 1 {
		t.Fatalf("credits ledger rows after mismatch = %d err=%v, want 1", count, err)
	}
}
