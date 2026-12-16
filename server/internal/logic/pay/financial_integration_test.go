//go:build integration

package pay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/payment"
	_ "hotgo/internal/logic/admin" // 触发 AdminOrder 等服务注册
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"

	_ "github.com/gogf/gf/contrib/drivers/mysql/v2"
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gctx"
)

// 本文件只在显式 opt-in 时使用专用一次性业务库运行，不连接应用数据库，也不发起任何真实三方请求。
const (
	payIntegrationEnv = "HOTGO_PAYMENT_INTEGRATION"
	payDsnEnv         = "HOTGO_PAYMENT_TEST_DSN"
	payDBPrefix       = "hotgo_business_acceptance"
	payFixtureMaxID   = int64(0x91ffffffffffff)
	payFixtureMinID   = int64(0x91000000000000)
)

type payFixture struct {
	db       gdb.DB
	ctx      context.Context
	dialect  string
	tag      string
	memberID int64
	orderID  int64
	orderSn  string
	payID    int64
	outSn    string
}

type payProviderOutcome struct {
	model    *payin.RefundModel
	err      error
	calls    int
	mu       sync.Mutex
	refundSn string
}

type testPayRefundService struct {
	service.IPayRefund
	outcome *payProviderOutcome
}

func (s *testPayRefundService) Refund(ctx context.Context, in *payin.PayRefundInp) (*payin.PayRefundModel, error) {
	return NewPayRefund().refund(ctx, in, func(...string) payment.PayClient {
		return &testPayClient{outcome: s.outcome}
	})
}

type testPayClient struct {
	payment.PayClient // 未使用的支付接口由真实客户端类型嵌入，测试只覆盖 Refund。
	outcome           *payProviderOutcome
}

func (c *testPayClient) Refund(_ context.Context, in payin.RefundInp) (*payin.RefundModel, error) {
	c.outcome.mu.Lock()
	c.outcome.calls++
	c.outcome.refundSn = in.RefundSn
	c.outcome.mu.Unlock()
	return c.outcome.model, c.outcome.err
}

func (o *payProviderOutcome) refundCalls() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

func configurePaymentIntegrationDB(t *testing.T, dsn, scheme string) {
	t.Helper()
	err := gdb.SetConfig(gdb.Config{
		gdb.DefaultGroupName: gdb.ConfigGroup{
			gdb.ConfigNode{Type: scheme, Link: dsn, Prefix: "hg_"},
		},
	})
	if err != nil {
		t.Fatalf("configure guarded integration database: %v", err)
	}
	if g.DB().GetConfig().Name != payDBPrefix {
		t.Fatalf("global DB still points to %q, want guarded %q", g.DB().GetConfig().Name, payDBPrefix)
	}
}

func paymentIntegrationDB(t *testing.T) (gdb.DB, string) {
	t.Helper()
	if os.Getenv(payIntegrationEnv) != "1" {
		t.Skipf("set %s=1 and %s to a dedicated loopback %s database", payIntegrationEnv, payDsnEnv, payDBPrefix)
	}
	dsn := os.Getenv(payDsnEnv)
	if dsn == "" {
		t.Fatalf("%s is required", payDsnEnv)
	}
	parts := strings.SplitN(dsn, ":", 2)
	if len(parts) != 2 {
		t.Fatalf("DSN must start with mysql: or pgsql:")
	}
	scheme := strings.ToLower(parts[0])
	if scheme != "mysql" && scheme != "pgsql" && scheme != "postgres" {
		t.Fatalf("unsupported DSN scheme %q", scheme)
	}
	db, err := gdb.New(gdb.ConfigNode{Type: scheme, Link: dsn})
	if err != nil {
		t.Fatal(err)
	}
	cfg := db.GetConfig()
	if ip := net.ParseIP(cfg.Host); ip == nil || !ip.IsLoopback() {
		t.Fatal("integration DSN host must be a loopback IP")
	}
	if cfg.Name != payDBPrefix {
		t.Fatalf("integration DSN database must be exactly %q", payDBPrefix)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := db.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatalf("database probe failed: %v", err)
	}
	return db, scheme
}

func randomPayTag(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(buf)
}

func newPayFixture(t *testing.T) *payFixture {
	t.Helper()
	db, dialect := paymentIntegrationDB(t)
	configurePaymentIntegrationDB(t, os.Getenv(payDsnEnv), dialect)
	tag := randomPayTag(t)
	rawID := "91" + tag
	memberID, err := strconv.ParseInt(rawID, 16, 64)
	if err != nil || memberID < payFixtureMinID || memberID > payFixtureMaxID {
		t.Fatalf("invalid fixture member id %q: %v", rawID, err)
	}
	orderSn := "PAYACC-" + tag
	ctx := context.WithValue(gctx.New(), consts.ContextHTTPKey, &model.Context{
		Module: consts.AppAdmin,
		User:   &model.Identity{Id: 1, App: consts.AppAdmin, RoleId: 1, RoleKey: consts.SuperRoleKey},
	})
	service.AdminMember().LoadSuperAdmin(ctx)
	if !service.AdminMember().VerifySuperId(ctx, 1) {
		t.Fatal("initial schema must contain the isolated test administrator")
	}

	f := &payFixture{db: db, ctx: ctx, dialect: dialect, tag: tag, memberID: memberID, orderSn: orderSn}
	// 专用 fixture 用户，绝不操作种子管理员或其他用户。
	_, err = db.Exec(ctx, `INSERT INTO hg_admin_member
		(id, dept_id, role_id, real_name, username, password_hash, salt, integral, balance,
		 sex, pid, level, tree, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,NOW(),NOW())`,
		memberID, 100, 10, "支付回归", "payacc"+tag, "x", "x", 0, 0, 1, 0, 1, "", 1)
	if err != nil {
		t.Fatalf("insert fixture member: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, cleanup := range []struct {
			query string
			arg   any
		}{
			{"DELETE FROM hg_pay_refund WHERE order_sn = ?", orderSn},
			{"DELETE FROM hg_admin_credits_log WHERE member_id = ?", memberID},
			{"DELETE FROM hg_pay_log WHERE order_sn = ?", orderSn},
			{"DELETE FROM hg_admin_order WHERE order_sn = ?", orderSn},
			{"DELETE FROM hg_admin_member WHERE id = ?", memberID},
		} {
			if _, err := db.Exec(cleanCtx, cleanup.query, cleanup.arg); err != nil {
				t.Errorf("fixture cleanup: %v", err)
			}
		}
	})
	_, err = db.Exec(ctx, `INSERT INTO hg_admin_order
		(member_id, order_type, product_id, order_sn, money, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,NOW(),NOW())`,
		memberID, consts.OrderTypeBalance, 0, orderSn, 100, consts.OrderStatusDone)
	if err != nil {
		t.Fatalf("insert fixture order: %v", err)
	}
	f.outSn = "PAYACC-OUT-" + tag
	_, err = db.Exec(ctx, `INSERT INTO hg_pay_log
		(member_id, app_id, addons_name, order_sn, order_group, subject, out_trade_no, transaction_id, pay_type,
		 pay_amount, actual_amount, pay_status, is_refund, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,NOW(),NOW())`,
		memberID, consts.AppAdmin, "", orderSn, consts.OrderGroupAdminOrder, "支付回归", f.outSn,
		"PAYACC-TX-"+tag, consts.PayTypeAliPay, 100, 100, consts.PayStatusOk, consts.RefundStatusNo, 1)
	if err != nil {
		t.Fatalf("insert fixture pay log: %v", err)
	}
	var payLog *entity.PayLog
	err = dao.PayLog.Ctx(ctx).Where(dao.PayLog.Columns().OrderSn, orderSn).Scan(&payLog)
	if err != nil || payLog == nil || payLog.Id <= 0 {
		t.Fatalf("read fixture pay log: %+v err=%v", payLog, err)
	}
	f.payID = payLog.Id
	var order *entity.AdminOrder
	err = dao.AdminOrder.Ctx(ctx).Where(dao.AdminOrder.Columns().OrderSn, orderSn).Scan(&order)
	if err != nil || order == nil || order.Id <= 0 {
		t.Fatalf("read fixture order: %+v err=%v", order, err)
	}
	f.orderID = order.Id
	return f
}

func (f *payFixture) balance(t *testing.T) float64 {
	t.Helper()
	var holder struct {
		Balance float64 `orm:"balance"`
	}
	err := dao.AdminMember.Ctx(f.ctx).Fields(dao.AdminMember.Columns().Balance).
		Where(dao.AdminMember.Columns().Id, f.memberID).Scan(&holder)
	if err != nil {
		t.Fatal(err)
	}
	return holder.Balance
}

// seedCreditLedger 写入与支付日志一致的原入账流水，供退款核对使用。
func (f *payFixture) seedCreditLedger(t *testing.T, amount float64) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, `INSERT INTO hg_admin_credits_log
		(member_id, app_id, addons_name, credit_type, credit_group, before_num, num, after_num, remark, map_id, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,NOW(),NOW())`,
		f.memberID, consts.AppAdmin, "", consts.CreditTypeBalance, consts.CreditGroupBalanceRecharge,
		0, amount, amount, "支付回归入账", f.orderID)
	if err != nil {
		t.Fatalf("seed credited ledger: %v", err)
	}
}

func (f *payFixture) payLog(t *testing.T) *entity.PayLog {
	t.Helper()
	var pay *entity.PayLog
	if err := dao.PayLog.Ctx(f.ctx).WherePri(f.payID).Scan(&pay); err != nil || pay == nil {
		t.Fatalf("read fixture pay log: %+v err=%v", pay, err)
	}
	return pay
}

func (f *payFixture) payRefundStatus(t *testing.T) int {
	t.Helper()
	var holder struct {
		IsRefund int `orm:"is_refund"`
	}
	err := dao.PayLog.Ctx(f.ctx).Fields(dao.PayLog.Columns().IsRefund).
		Where(dao.PayLog.Columns().Id, f.payID).Scan(&holder)
	if err != nil {
		t.Fatal(err)
	}
	return holder.IsRefund
}

func (f *payFixture) payRefundSn(t *testing.T) string {
	t.Helper()
	var holder struct {
		RefundSn string `orm:"refund_sn"`
	}
	err := dao.PayLog.Ctx(f.ctx).Fields(dao.PayLog.Columns().RefundSn).
		Where(dao.PayLog.Columns().Id, f.payID).Scan(&holder)
	if err != nil {
		t.Fatal(err)
	}
	return holder.RefundSn
}

func (f *payFixture) orderStatus(t *testing.T) int {
	t.Helper()
	var holder struct {
		Status int `orm:"status"`
	}
	err := dao.AdminOrder.Ctx(f.ctx).Fields(dao.AdminOrder.Columns().Status).
		Where(dao.AdminOrder.Columns().Id, f.orderID).Scan(&holder)
	if err != nil {
		t.Fatal(err)
	}
	return holder.Status
}

func (f *payFixture) refundCount(t *testing.T) int {
	t.Helper()
	count, err := dao.PayRefund.Ctx(f.ctx).Where(dao.PayRefund.Columns().OrderSn, f.orderSn).Count()
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func (f *payFixture) setBalance(t *testing.T, amount float64) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_member SET balance = ? WHERE id = ?", amount, f.memberID)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *payFixture) setOrderStatus(t *testing.T, status int) {
	t.Helper()
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", status, f.orderID)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *payFixture) constraintName(kind string) string {
	return fmt.Sprintf("hotgo_paytest_%s_%s", kind, f.tag)
}

func (f *payFixture) addLocalFailureConstraint(t *testing.T, kind, table, column string) {
	t.Helper()
	name := f.constraintName(kind)
	statement := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s <> %d)", table, name, column, f.memberID)
	if _, err := f.db.Exec(f.ctx, statement); err != nil {
		t.Fatalf("add scoped failure constraint: %v", err)
	}
	t.Cleanup(func() { f.dropLocalFailureConstraint(t, kind, table) })
}

func (f *payFixture) dropLocalFailureConstraint(t *testing.T, kind, table string) {
	t.Helper()
	name := f.constraintName(kind)
	statement := fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s", table, name)
	if f.dialect == "mysql" {
		statement = fmt.Sprintf("ALTER TABLE %s DROP CHECK %s", table, name)
	}
	if _, err := f.db.Exec(context.Background(), statement); err != nil && !strings.Contains(err.Error(), "not found in the table") {
		t.Errorf("drop scoped failure constraint failed: %v", err)
	}
}

func (f *payFixture) refund(t *testing.T, outcome *payProviderOutcome) (*payin.PayRefundModel, error) {
	t.Helper()
	return NewPayRefund().refund(f.ctx, &payin.PayRefundInp{
		OrderSn:     f.orderSn,
		RefundMoney: 100,
		Reason:      "支付回归",
		Remark:      f.tag,
	}, func(...string) payment.PayClient { return &testPayClient{outcome: outcome} })
}

func (f *payFixture) acceptRefund(t *testing.T, outcome *payProviderOutcome) error {
	t.Helper()
	original := service.PayRefund()
	service.RegisterPayRefund(&testPayRefundService{IPayRefund: original, outcome: outcome})
	t.Cleanup(func() { service.RegisterPayRefund(original) })
	return service.AdminOrder().AcceptRefund(f.ctx, &adminin.OrderAcceptRefundInp{
		Id: f.orderID, Status: consts.OrderStatusReturned, Remark: f.tag,
	})
}

// TestPayIntegrationRefundSuccess 使用受控 provider 验证三方受理后的本地原子落库。
func TestPayIntegrationRefundSuccess(t *testing.T) {
	f := newPayFixture(t)
	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	res, err := f.refund(t, outcome)
	if err != nil || res == nil || res.Rejected {
		t.Fatalf("refund success: res=%+v err=%v", res, err)
	}
	if outcome.refundCalls() != 1 {
		t.Fatalf("provider calls = %d, want 1", outcome.refundCalls())
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusAgree {
		t.Fatalf("pay log status = %d, want %d", got, consts.RefundStatusAgree)
	}
	if got := f.refundCount(t); got != 1 {
		t.Fatalf("refund rows = %d, want 1", got)
	}
}

// TestPayIntegrationConfirmedRejectionCompensates 已确认未退款时允许补偿并重试。
func TestPayIntegrationConfirmedRejectionCompensates(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)

	outcome := &payProviderOutcome{model: &payin.RefundModel{Rejected: true}, err: gerror.New("provider declined")}
	err := f.acceptRefund(t, outcome)
	if err == nil {
		t.Fatal("confirmed rejection must return provider error")
	}
	if got := f.payRefundSn(t); got != "" {
		t.Fatalf("refund reservation should be cleared, got %q", got)
	}
	if f.payRefundStatus(t) != consts.RefundStatusNo || f.orderStatus(t) != consts.OrderStatusReturnRequest || math.Abs(f.balance(t)-100) > 0.001 {
		t.Fatal("confirmed rejection did not restore the balance and retryable state")
	}

	ok := &payProviderOutcome{model: &payin.RefundModel{}}
	err = f.acceptRefund(t, ok)
	if err != nil {
		t.Fatalf("retry after confirmed rejection: %v", err)
	}
	if f.orderStatus(t) != consts.OrderStatusReturned || math.Abs(f.balance(t)) > 0.001 {
		t.Fatal("successful retry did not retain the debit and finish the order")
	}
	if ok.refundCalls() != 1 {
		t.Fatalf("retry provider calls = %d, want 1", ok.refundCalls())
	}
	if got := f.refundCount(t); got != 1 {
		t.Fatalf("refund rows after retry = %d, want 1", got)
	}
}

// TestPayIntegrationUnknownTimeoutHoldsReservation 结果未知时保留占位、余额与订单状态，不能自动补偿。
func TestPayIntegrationUnknownTimeoutHoldsReservation(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	outcome := &payProviderOutcome{err: gerror.New("provider timeout")}
	res, err := f.refund(t, outcome)
	if err == nil {
		t.Fatal("unknown timeout must return error")
	}
	if res == nil || res.Rejected {
		t.Fatalf("unknown timeout must not report Rejected, got %+v", res)
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusApply {
		t.Fatalf("unknown refund status = %d, want %d", got, consts.RefundStatusApply)
	}
	sn := f.payRefundSn(t)
	if sn == "" {
		t.Fatal("refund reservation was not retained")
	}
	if got := f.refundCount(t); got != 0 {
		t.Fatalf("unexpected refund rows = %d", got)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100", got)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturnRequest {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusReturnRequest)
	}
}

// TestPayIntegrationAcceptedRefundWithLocalWriteFailureHoldsFunds 外部已受理但本地退款记录写入失败时不得放松占位。
func TestPayIntegrationAcceptedRefundWithLocalWriteFailureHoldsFunds(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	f.addLocalFailureConstraint(t, "pay_refund", "hg_pay_refund", "member_id")

	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	err := f.acceptRefund(t, outcome)
	if err == nil || !strings.Contains(err.Error(), "本地记录未完成") {
		t.Fatalf("local refund insert failure err = %v", err)
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusApply {
		t.Fatalf("pay log status = %d, want %d after local failure", got, consts.RefundStatusApply)
	}
	if got := f.payRefundSn(t); got == "" {
		t.Fatal("refund serial was lost after local failure")
	}
	if got := f.refundCount(t); got != 0 {
		t.Fatalf("unexpected refund rows = %d", got)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0; accepted refund must not restore funds", got)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturning {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusReturning)
	}
}

// TestPayIntegrationInsufficientBalanceNeverCallsProvider 余额不足时事务回滚，且不会触碰受控 provider。
func TestPayIntegrationInsufficientBalanceNeverCallsProvider(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 1)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	outcome := &payProviderOutcome{model: &payin.RefundModel{}}
	err := f.acceptRefund(t, outcome)
	if err == nil {
		t.Fatal("insufficient balance must fail AcceptRefund")
	}
	if outcome.refundCalls() != 0 {
		t.Fatalf("provider calls = %d, want 0", outcome.refundCalls())
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturnRequest {
		t.Fatalf("order status = %d, want %d after rollback", got, consts.OrderStatusReturnRequest)
	}
	if got := f.balance(t); math.Abs(got-1) > 0.001 {
		t.Fatalf("balance = %v, want 1", got)
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusNo {
		t.Fatalf("pay log status = %d, want %d", got, consts.RefundStatusNo)
	}
}

// TestPayIntegrationAcceptRefundUnknownHoldsBalanceAndOrder 通过 IPayRefund 包装器验证未知失败不触发补偿。
func TestPayIntegrationAcceptRefundUnknownHoldsBalanceAndOrder(t *testing.T) {
	f := newPayFixture(t)
	f.seedCreditLedger(t, 100)
	f.setBalance(t, 100)
	f.setOrderStatus(t, consts.OrderStatusReturnRequest)
	outcome := &payProviderOutcome{err: gerror.New("provider timeout")}
	err := f.acceptRefund(t, outcome)
	if err == nil {
		t.Fatal("unknown refund result must fail AcceptRefund")
	}
	if outcome.refundCalls() != 1 {
		t.Fatalf("provider calls = %d, want 1", outcome.refundCalls())
	}
	if got := f.orderStatus(t); got != consts.OrderStatusReturning {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusReturning)
	}
	if got := f.balance(t); math.Abs(got-0) > 0.001 {
		t.Fatalf("balance = %v, want 0 (debit retained)", got)
	}
	if got := f.payRefundStatus(t); got != consts.RefundStatusApply {
		t.Fatalf("pay log status = %d, want %d", got, consts.RefundStatusApply)
	}
}

// TestPayIntegrationLedgerFailureRollsBackCallback 充值回调余额流水插入失败时订单与余额必须一起回滚。
func TestPayIntegrationLedgerFailureRollsBackCallback(t *testing.T) {
	f := newPayFixture(t)
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.db.Exec(f.ctx, "UPDATE hg_pay_log SET pay_amount = 100, actual_amount = 100, pay_status = ? WHERE id = ?", consts.PayStatusWait, f.payID)
	if err != nil {
		t.Fatal(err)
	}
	f.addLocalFailureConstraint(t, "credits_log", "hg_admin_credits_log", "member_id")

	pay := &entity.PayLog{
		OrderSn: f.orderSn, OutTradeNo: f.outSn, AppId: consts.AppAdmin, OrderGroup: consts.OrderGroupAdminOrder,
		MemberId: f.memberID, ActualAmount: 100, Subject: "支付回归",
	}
	err = service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay})
	if err == nil {
		t.Fatal("ledger insert failure must fail callback")
	}
	if got := f.orderStatus(t); got != consts.OrderStatusNotPay {
		t.Fatalf("order status = %d, want %d after rollback", got, consts.OrderStatusNotPay)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0", got)
	}
	count, err := dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("unexpected credits ledger row after atomic rollback")
	}
}

// TestPayIntegrationCallbackIdempotenceConcurrent 并发重复回调只允许一次入账。
func TestPayIntegrationCallbackIdempotenceConcurrent(t *testing.T) {
	f := newPayFixture(t)
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID)
	if err != nil {
		t.Fatal(err)
	}
	pay := f.payLog(t)
	pay.ActualAmount = 100
	const n = 8
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent callback error: %v", err)
		}
	}
	if got := f.orderStatus(t); got != consts.OrderStatusDone {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusDone)
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100 after concurrent callbacks", got)
	}
	count, err := dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("credits ledger rows = %d, want 1", count)
	}
}

// TestPayIntegrationCallbackInsufficientAmount 三方实付不足时拒绝入账。
func TestPayIntegrationCallbackInsufficientAmount(t *testing.T) {
	f := newPayFixture(t)
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID)
	if err != nil {
		t.Fatal(err)
	}
	pay := &entity.PayLog{
		OrderSn: f.orderSn, OutTradeNo: f.outSn, AppId: consts.AppAdmin, OrderGroup: consts.OrderGroupAdminOrder,
		MemberId: f.memberID, ActualAmount: 99.98, Subject: "支付回归",
	}
	err = service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay})
	if err == nil || !strings.Contains(err.Error(), "支付金额") {
		t.Fatalf("insufficient amount err = %v", err)
	}
	if got := f.orderStatus(t); got != consts.OrderStatusNotPay {
		t.Fatalf("order status = %d, want %d", got, consts.OrderStatusNotPay)
	}
	if got := f.balance(t); math.Abs(got) > 0.001 {
		t.Fatalf("balance = %v, want 0", got)
	}
}

// TestPayIntegrationCallbackSequentialDuplicate 顺序重复回调必须保持幂等。
func TestPayIntegrationCallbackSequentialDuplicate(t *testing.T) {
	f := newPayFixture(t)
	_, err := f.db.Exec(f.ctx, "UPDATE hg_admin_order SET status = ? WHERE id = ?", consts.OrderStatusNotPay, f.orderID)
	if err != nil {
		t.Fatal(err)
	}
	pay := f.payLog(t)
	pay.ActualAmount = 100
	for i := 0; i < 2; i++ {
		if err := service.AdminOrder().PayNotify(f.ctx, &payin.NotifyCallFuncInp{Pay: pay}); err != nil {
			t.Fatalf("callback %d: %v", i+1, err)
		}
	}
	if got := f.balance(t); math.Abs(got-100) > 0.001 {
		t.Fatalf("balance = %v, want 100", got)
	}
	count, err := dao.AdminCreditsLog.Ctx(f.ctx).Where(dao.AdminCreditsLog.Columns().MemberId, f.memberID).Count()
	if err != nil || count != 1 {
		t.Fatalf("credits ledger rows = %d, err=%v, want 1", count, err)
	}
}
