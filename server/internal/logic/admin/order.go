// Package admin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package admin

import (
	"context"
	"fmt"
	"math"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/hgorm"
	"hotgo/internal/library/hgorm/handler"
	"hotgo/internal/library/hgorm/hook"
	"hotgo/internal/library/payment"
	"hotgo/internal/library/payment/notify"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/form"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"
	"hotgo/internal/websocket"
	"hotgo/utility/convert"
	"hotgo/utility/excel"
	"hotgo/utility/simple"
	"hotgo/utility/validate"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/util/gconv"
)

type sAdminOrder struct{}

func NewAdminOrder() *sAdminOrder {
	return &sAdminOrder{}
}

func init() {
	service.RegisterAdminOrder(NewAdminOrder())
}

// Model 充值订单ORM模型
func (s *sAdminOrder) Model(ctx context.Context, option ...*handler.Option) *gdb.Model {
	return handler.Model(dao.AdminOrder.Ctx(ctx), option...)
}

// updateRefund 只允许从期望状态变更，防止两个受理请求互相覆盖。
func (s *sAdminOrder) updateRefund(ctx context.Context, id int64, from int, data g.Map) error {
	cols := dao.AdminOrder.Columns()
	result, err := s.Model(ctx).Where(cols.Id, id).Where(cols.Status, from).Data(data).Update()
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return gerror.New("订单退款状态已变化，请刷新后再操作")
	}
	return nil
}

// refundVerification 汇总自动退款所需的全部本地证据。
// 资金保守原则：只有唯一支付记录、归属一致、原入账流水与渠道可退额一致且无历史退款时，
// 才允许自动冲回余额；其余情况保持待核对，不改钱、不调用渠道。
type refundVerification struct {
	Pay        *entity.PayLog
	Credited   float64 // 已核实的历史入账金额（来自资金流水）
	Refundable float64 // 渠道可退资金（新字段为空时兼容旧实付）
	AlreadyOut float64 // 已成功退款金额
	MemberId   int64
}

// verifyRefundable 基于真实支付记录和资金流水核对退款前置条件。
func (s *sAdminOrder) verifyRefundable(ctx context.Context, order *entity.AdminOrder) (*refundVerification, error) {
	cols := dao.PayLog.Columns()
	var pays []*entity.PayLog
	if err := service.Pay().Model(ctx).Where(cols.OrderSn, order.OrderSn).
		Where(cols.PayStatus, consts.PayStatusOk).OrderAsc(cols.Id).Scan(&pays); err != nil {
		return nil, err
	}
	if len(pays) != 1 {
		return nil, gerror.New("订单存在多条或没有已支付记录，退款需人工核对")
	}
	pay := pays[0]
	if pay.MemberId != order.MemberId || pay.AppId != consts.AppAdmin ||
		pay.OrderGroup != consts.OrderGroupAdminOrder || pay.TransactionId == "" {
		return nil, gerror.New("支付记录归属或交易号不一致，退款需人工核对")
	}

	// 原入账金额必须来自已落库的资金流水，不能从订单标价或渠道实付推算。
	var credits []*entity.AdminCreditsLog
	if err := dao.AdminCreditsLog.Ctx(ctx).
		Where(dao.AdminCreditsLog.Columns().MapId, order.Id).
		Where(dao.AdminCreditsLog.Columns().CreditGroup, consts.CreditGroupBalanceRecharge).
		Where(dao.AdminCreditsLog.Columns().CreditType, consts.CreditTypeBalance).
		Scan(&credits); err != nil {
		return nil, err
	}
	if len(credits) != 1 {
		return nil, gerror.New("充值入账流水不唯一或缺失，退款需人工核对")
	}
	credited := credits[0].Num
	if credited <= 0 || math.IsNaN(credited) || math.IsInf(credited, 0) || credits[0].MemberId != order.MemberId {
		return nil, gerror.New("充值入账流水金额或归属不合法，退款需人工核对")
	}

	var refundRows []*entity.PayRefund
	if err := dao.PayRefund.Ctx(ctx).Where(dao.PayRefund.Columns().OrderSn, order.OrderSn).
		Where(dao.PayRefund.Columns().Status, consts.RefundStatusAgree).Scan(&refundRows); err != nil {
		return nil, err
	}
	var already float64
	for _, row := range refundRows {
		if row != nil && row.RefundMoney > 0 {
			already += row.RefundMoney
		}
	}

	return &refundVerification{
		Pay: pay, Credited: credited, Refundable: payment.RefundableFunds(pay),
		AlreadyOut: already, MemberId: order.MemberId,
	}, nil
}

// refundDecision 根据核对结果决定自动退款金额；不相等时不自动改钱。
func refundDecision(v *refundVerification) (float64, error) {
	if v == nil || v.AlreadyOut > 0 {
		return 0, gerror.New("订单已有成功退款，后续退款需人工核对，禁止自动多发")
	}
	if math.IsNaN(v.Refundable) || math.IsInf(v.Refundable, 0) || v.Refundable <= 0 {
		return 0, gerror.New("渠道实付金额不合法，退款需人工核对")
	}
	// 历史折扣单：原入账100、渠道只退80时，差额没有已核实资金依据，禁止自动冲回或补差。
	if math.Abs(v.Credited-v.Refundable) > 0.005 {
		return 0, gerror.Newf("原入账[%v]与渠道可退[%v]不一致，退款需人工核对，禁止自动改钱", v.Credited, v.Refundable)
	}
	return v.Refundable, nil
}

// AcceptRefund 受理申请退款
func (s *sAdminOrder) AcceptRefund(ctx context.Context, in *adminin.OrderAcceptRefundInp) (err error) {
	if err = validate.PreFilter(ctx, in); err != nil {
		return
	}
	view, err := s.View(ctx, &adminin.OrderViewInp{Id: in.Id})
	if err != nil {
		return err
	}

	if view == nil {
		err = gerror.New("订单不存在")
		return
	}

	if view.Status != consts.OrderStatusReturnRequest {
		err = gerror.New("当前订单状态不是申请退款状态，无需受理")
		return
	}

	if in.Status == consts.OrderStatusReturnRequest {
		return nil
	}
	if in.Status == consts.OrderStatusReturnReject {
		return s.updateRefund(ctx, in.Id, consts.OrderStatusReturnRequest, g.Map{
			dao.AdminOrder.Columns().Status:             in.Status,
			dao.AdminOrder.Columns().RejectRefundReason: in.RejectRefundReason,
		})
	}

	// 已存在成功退款记录时，只在本订单确有对应充值流水且归属一致时修正状态；
	// 不扣余额、不调用渠道、不把无关流水的退款当成当前订单已退。
	agreed, countErr := dao.PayRefund.Ctx(ctx).
		Where(dao.PayRefund.Columns().OrderSn, view.OrderSn).
		Where(dao.PayRefund.Columns().Status, consts.RefundStatusAgree).Count()
	if countErr != nil {
		return countErr
	}
	if agreed > 0 {
		verification, vErr := s.verifyRefundable(ctx, &view.AdminOrder)
		if vErr != nil || verification == nil {
			return gerror.New("订单已有退款记录，但资金证据不足，需人工核对，不能自动改状态")
		}
		return s.updateRefund(ctx, in.Id, consts.OrderStatusReturnRequest, g.Map{
			dao.AdminOrder.Columns().Status: consts.OrderStatusReturned,
		})
	}

	// 同意退款：先核对唯一支付记录、原入账流水和渠道可退额，三者一致才允许自动退款。
	// 折扣/多笔/归属不符/部分已退一律保持待核对，不改钱。
	verification, err := s.verifyRefundable(ctx, &view.AdminOrder)
	if err != nil {
		return err
	}
	refundAmount, err := refundDecision(verification)
	if err != nil {
		return err
	}

	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) (err error) {
		if err = s.updateRefund(ctx, in.Id, consts.OrderStatusReturnRequest, g.Map{
			dao.AdminOrder.Columns().Status:             consts.OrderStatusReturning,
			dao.AdminOrder.Columns().RejectRefundReason: in.RejectRefundReason,
		}); err != nil {
			return err
		}

		// SaveBalance 内部使用 WhereGTE + Decrement 条件扣减，余额不足时直接返回错误并回滚事务
		_, err = service.AdminCreditsLog().SaveBalance(ctx, &adminin.CreditsLogSaveBalanceInp{
			MemberId:    view.MemberId,
			AppId:       contexts.GetModule(ctx),
			AddonsName:  contexts.GetAddonName(ctx),
			CreditGroup: consts.CreditGroupBalanceRefund,
			Num:         -refundAmount,
			MapId:       view.Id,
			Remark:      fmt.Sprintf("余额退款:%v", in.Remark),
		})
		return err
	})
	if err != nil {
		return
	}

	// 只有已确认未退款时才回退余额；超时或平台受理后的落库失败必须保留退款中状态。
	// 已存在成功退款记录时仅修正订单状态，不重复加回余额。
	compensate := func(compensateErr error, rejected bool) {
		refundCount, countErr := dao.PayRefund.Ctx(ctx).
			Where(dao.PayRefund.Columns().OrderSn, view.OrderSn).
			Where(dao.PayRefund.Columns().Status, consts.RefundStatusAgree).
			Count()
		if countErr != nil {
			g.Log().Errorf(ctx, "订单[%v]查询退款记录失败，暂停自动补偿 err:%+v", view.OrderSn, countErr)
			return
		}
		if refundCount > 0 {
			// 外部退款已成功：只在退款记录确属本单（按订单号+会员过滤）时保留扣减并修正状态。
			// 不得因为别处的成功退款而把当前订单标为已退。
			var match *entity.PayRefund
			checkErr := dao.PayRefund.Ctx(ctx).
				Where(dao.PayRefund.Columns().OrderSn, view.OrderSn).
				Where(dao.PayRefund.Columns().MemberId, view.MemberId).
				Where(dao.PayRefund.Columns().Status, consts.RefundStatusAgree).
				Where(dao.PayRefund.Columns().RefundMoney, refundAmount).
				Scan(&match)
			if checkErr != nil || match == nil {
				g.Log().Warningf(ctx, "订单[%v]退款记录与本单资金证据不一致，保留待核对 err:%+v", view.OrderSn, checkErr)
				return
			}
			e := s.updateRefund(ctx, in.Id, consts.OrderStatusReturning, g.Map{
				dao.AdminOrder.Columns().Status: consts.OrderStatusReturned,
			})
			if e != nil {
				g.Log().Errorf(ctx, "订单[%v]三方退款记录已存在但订单状态修正失败，需人工核对 err:%+v", view.OrderSn, e)
			}
			return
		}
		if !rejected {
			g.Log().Warningf(ctx, "订单[%v]退款结果未确认，保留余额扣减与退款中状态，需人工核对 err:%+v", view.OrderSn, compensateErr)
			return
		}
		if e := g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) (err error) {
			if err = s.updateRefund(ctx, in.Id, consts.OrderStatusReturning, g.Map{
				dao.AdminOrder.Columns().Status: consts.OrderStatusReturnRequest,
			}); err != nil {
				return err
			}
			_, err = service.AdminCreditsLog().SaveBalance(ctx, &adminin.CreditsLogSaveBalanceInp{
				MemberId:    view.MemberId,
				AppId:       contexts.GetModule(ctx),
				AddonsName:  contexts.GetAddonName(ctx),
				CreditGroup: consts.CreditGroupBalanceRefund,
				Num:         refundAmount,
				MapId:       view.Id,
				Remark:      fmt.Sprintf("三方退款失败，余额回退:%v", in.Remark),
			})
			return err
		}); e != nil {
			g.Log().Errorf(ctx, "订单[%v]三方退款失败后本地补偿失败，需人工核对 err:%+v", view.OrderSn, e)
		}
		g.Log().Warningf(ctx, "订单[%v]三方退款失败，已尝试回退本地余额与订单状态 err:%+v", view.OrderSn, compensateErr)
	}

	refundResult, err := service.PayRefund().Refund(ctx, &payin.PayRefundInp{
		OrderSn:     view.OrderSn,
		RefundMoney: refundAmount,
		Reason:      view.RefundReason,
		Remark:      in.Remark,
	})
	if err != nil {
		compensate(err, refundResult != nil && refundResult.Rejected)
		return
	}

	// 三方确认成功且本地退款记录已提交，才能置为已退款。
	return s.updateRefund(ctx, in.Id, consts.OrderStatusReturning, g.Map{
		dao.AdminOrder.Columns().Status: consts.OrderStatusReturned,
	})
}

// ApplyRefund 申请退款
func (s *sAdminOrder) ApplyRefund(ctx context.Context, in *adminin.OrderApplyRefundInp) (err error) {
	view, err := s.View(ctx, &adminin.OrderViewInp{Id: in.Id})
	if err != nil {
		return err
	}

	if view == nil {
		err = gerror.New("订单不存在")
		return
	}

	if view.Status == consts.OrderStatusReturnRequest {
		err = gerror.New("当前订单退款正在申请处理，请勿重复提交！")
		return
	}

	if view.Status != consts.OrderStatusDone {
		err = gerror.New("当前订单状态不支持申请退款，如有疑问请联系管理员！")
		return
	}

	update := g.Map{
		dao.AdminOrder.Columns().Status:       consts.OrderStatusReturnRequest,
		dao.AdminOrder.Columns().RefundReason: in.RefundReason,
	}

	return s.updateRefund(ctx, in.Id, consts.OrderStatusDone, update)
}

// PayNotify 支付成功通知
func (s *sAdminOrder) PayNotify(ctx context.Context, in *payin.NotifyCallFuncInp) (err error) {
	if in == nil || in.Pay == nil {
		return gerror.New("支付回调参数不能为空")
	}
	return s.creditRecharge(ctx, in.Pay)
}

// creditRecharge 将已验签且实付覆盖订单金额的支付记录原子入账。
// 该函数只允许由支付通知或管理端补跑调用，绝不向渠道发起请求。
func (s *sAdminOrder) creditRecharge(ctx context.Context, pay *entity.PayLog) (err error) {
	cols := dao.AdminOrder.Columns()
	var order *entity.AdminOrder
	if err = s.Model(ctx).Where(cols.OrderSn, pay.OrderSn).Scan(&order); err != nil {
		return
	}
	if order == nil {
		return gerror.New("订单不存在")
	}

	if order.Status == consts.OrderStatusDone {
		// 已入账视为重复通知，返回成功保证幂等。
		return nil
	}
	if order.Status != consts.OrderStatusNotPay {
		// 已退款、关闭等非待入账状态保持可见待核对，禁止凭通知改资金状态。
		return gerror.Newf("订单状态为%v，不是待付款，不能入账，请人工核对", order.Status)
	}
	if order.MemberId != pay.MemberId || pay.AppId != consts.AppAdmin || pay.OrderGroup != consts.OrderGroupAdminOrder {
		return gerror.New("支付记录与充值订单归属不一致，拒绝入账")
	}

	// 以数据库当前支付记录为准，拒绝基于陈旧回调报文在退款后再入账。
	// 用业务单号+商户单号定位，兼容尚无主键的测试回调构造。
	payCols := dao.PayLog.Columns()
	var stored *entity.PayLog
	if err = dao.PayLog.Ctx(ctx).Where(payCols.OrderSn, pay.OrderSn).
		Where(payCols.OutTradeNo, pay.OutTradeNo).Scan(&stored); err != nil {
		return
	}
	if stored == nil || stored.IsRefund != consts.RefundStatusNo {
		return gerror.New("支付记录退款状态已变化，拒绝入账")
	}
	if pay.TransactionId != "" && stored.TransactionId != pay.TransactionId {
		return gerror.New("支付记录交易号不一致，拒绝入账")
	}
	var credited int
	credited, err = dao.AdminCreditsLog.Ctx(ctx).
		Where(dao.AdminCreditsLog.Columns().MapId, order.Id).
		Where(dao.AdminCreditsLog.Columns().CreditGroup, consts.CreditGroupBalanceRecharge).Count()
	if err != nil {
		return
	}
	if credited > 0 {
		return gerror.New("订单已有充值入账流水，拒绝重复入账")
	}

	// 实付金额必须覆盖订单金额。退款后的重复回调不再改变资金。
	if !notify.ActualCovers(pay.ActualAmount, order.Money) {
		return gerror.Newf("支付金额[%v]未覆盖订单金额[%v]，拒绝入账", pay.ActualAmount, order.Money)
	}

	var success bool
	err = dao.AdminOrder.Transaction(ctx, func(ctx context.Context, _ gdb.TX) error {
		// 条件更新保证并发下只有一个通知能执行入账。
		result, err := s.Model(ctx).Where(cols.Id, order.Id).Where(cols.Status, consts.OrderStatusNotPay).
			Data(g.Map{cols.Status: consts.OrderStatusDone}).Update()
		if err != nil {
			return err
		}
		ret, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if ret == 0 {
			g.Log().Warningf(ctx, "订单[%v]已被并发处理，本次支付通知忽略", order.OrderSn)
			return nil
		}

		_, err = service.AdminCreditsLog().SaveBalance(ctx, &adminin.CreditsLogSaveBalanceInp{
			MemberId:    order.MemberId,
			AppId:       pay.AppId,
			AddonsName:  pay.AddonsName,
			CreditGroup: consts.CreditGroupBalanceRecharge,
			Num:         order.Money,
			MapId:       order.Id,
			Remark:      pay.Subject,
		})
		if err != nil {
			return err
		}
		success = true
		return nil
	})
	if err != nil || !success {
		return
	}

	// 只推送订单号等定位信息，避免把渠道原文推送到客户端。
	response := &websocket.WResponse{
		Event: "admin/order/notify",
		Data:  g.Map{"orderSn": order.OrderSn, "status": consts.OrderStatusDone},
	}
	simple.SafeGo(ctx, func(ctx context.Context) {
		websocket.SendToUser(consts.AppAdmin, order.MemberId, response)
	})
	return nil
}

// ReconcileNotify 管理端对“渠道已支付但业务回调失败”的订单补跑本地入账。
// 仅读取已验签落库的支付记录，不调用渠道、不修改支付状态、不猜测未确认的资金结果。
func (s *sAdminOrder) ReconcileNotify(ctx context.Context, in *adminin.OrderReconcileNotifyInp) error {
	if err := validate.PreFilter(ctx, in); err != nil {
		return err
	}
	view, err := s.View(ctx, &adminin.OrderViewInp{Id: in.Id})
	if err != nil {
		return err
	}
	if view == nil {
		return gerror.New("订单不存在或无权操作")
	}
	if view.Status == consts.OrderStatusDone {
		return nil
	}
	if view.Status != consts.OrderStatusNotPay {
		return gerror.New("订单不是待入账状态，不能补跑支付通知，请人工核对")
	}

	cols := dao.PayLog.Columns()
	var pays []*entity.PayLog
	if err := service.Pay().Model(ctx).Where(cols.OrderSn, view.OrderSn).
		Where(cols.PayStatus, consts.PayStatusOk).OrderAsc(cols.Id).Scan(&pays); err != nil {
		return err
	}
	if len(pays) != 1 {
		return gerror.New("订单已支付记录不唯一或不存在，不能补跑，请人工核对渠道交易")
	}
	pay := pays[0]
	if pay.TransactionId == "" || pay.MemberId != view.MemberId ||
		pay.AppId != consts.AppAdmin || pay.OrderGroup != consts.OrderGroupAdminOrder ||
		pay.IsRefund != consts.RefundStatusNo {
		return gerror.New("支付记录归属、交易号或退款状态不一致，不能补跑，请人工核对")
	}
	count, err := dao.AdminCreditsLog.Ctx(ctx).
		Where(dao.AdminCreditsLog.Columns().MapId, view.Id).
		Where(dao.AdminCreditsLog.Columns().CreditGroup, consts.CreditGroupBalanceRecharge).Count()
	if err != nil {
		return err
	}
	if count > 0 {
		return gerror.New("订单已有充值入账流水，不能补跑，请人工核对")
	}

	if err := s.creditRecharge(ctx, pay); err != nil {
		return gerror.Wrap(err, "支付通知补跑未达到入账条件，订单已保留待核对")
	}
	return nil
}

// ReconcilePending 查询“渠道已支付但业务仍待付款”的充值订单摘要，供对账告警和人工核对使用。
// 只读，不修改资金状态，不请求支付渠道；单笔实付是否覆盖订单金额由补跑入口再次校验。
func (s *sAdminOrder) ReconcilePending(ctx context.Context, in *adminin.OrderReconcilePendingInp) (list []*adminin.OrderReconcilePendingModel, err error) {
	if in == nil {
		in = &adminin.OrderReconcilePendingInp{}
	}
	if err = validate.PreFilter(ctx, in); err != nil {
		return
	}
	orderCols := dao.AdminOrder.Columns()
	payCols := dao.PayLog.Columns()
	var orders []*entity.AdminOrder
	// 先按已验签支付记录过滤，再限制订单数；如果先截取待付款订单再筛支付日志，
	// 较早的已支付未入账订单会被大量普通未支付订单永久挤出扫描窗口。
	paidOrderSns := service.Pay().Model(ctx).Fields(payCols.OrderSn).
		Where(payCols.PayStatus, consts.PayStatusOk)
	err = s.Model(ctx).Where(orderCols.Status, consts.OrderStatusNotPay).
		WhereIn(orderCols.OrderSn, paidOrderSns).
		OrderDesc(orderCols.Id).Limit(in.Limit).Scan(&orders)
	if err != nil || len(orders) == 0 {
		if err != nil {
			return
		}
		return []*adminin.OrderReconcilePendingModel{}, nil
	}
	orderSns := make([]string, 0, len(orders))
	orderById := make(map[string]*entity.AdminOrder, len(orders))
	for _, order := range orders {
		orderSns = append(orderSns, order.OrderSn)
		orderById[order.OrderSn] = order
	}
	var pays []*entity.PayLog
	if err = service.Pay().Model(ctx).WhereIn(payCols.OrderSn, orderSns).
		Where(payCols.PayStatus, consts.PayStatusOk).
		OrderAsc(payCols.Id).Scan(&pays); err != nil {
		return
	}
	// 以已验签支付记录为准，每笔待付款订单最多展示一条已支付记录，不猜测未确认结果。
	list = make([]*adminin.OrderReconcilePendingModel, 0, len(pays))
	seen := make(map[string]struct{}, len(pays))
	for _, pay := range pays {
		order := orderById[pay.OrderSn]
		if order == nil {
			continue
		}
		if _, ok := seen[pay.OrderSn]; ok {
			continue
		}
		seen[pay.OrderSn] = struct{}{}
		item := &adminin.OrderReconcilePendingModel{
			Id: order.Id, OrderSn: order.OrderSn, Money: order.Money,
			ActualAmount: pay.ActualAmount, OutTradeNo: pay.OutTradeNo, PayType: pay.PayType,
		}
		if order.CreatedAt != nil {
			item.CreatedAt = order.CreatedAt.String()
		}
		list = append(list, item)
	}
	return
}

// Create 创建充值订单
func (s *sAdminOrder) Create(ctx context.Context, in *adminin.OrderCreateInp) (res *adminin.OrderCreateModel, err error) {
	if err = validate.PreFilter(ctx, in); err != nil {
		return nil, err
	}
	var (
		subject = "支付订单"
		orderSn = payment.GenOrderSn(ctx)
	)

	switch in.OrderType {
	case consts.OrderTypeBalance:
		subject = fmt.Sprintf("余额充值:￥%v", in.Money)
	case consts.OrderTypeProduct:
		// 商品订单需要服务端读取商品定价，暂未开放，避免使用客户端传入金额
		err = gerror.New("商品订单暂未开放")
		return

	default:
		err = gerror.New("不支持的订单类型")
		return
	}

	res = new(adminin.OrderCreateModel)
	if _, err = s.Model(ctx).Data(entity.AdminOrder{
		MemberId:  contexts.GetUserId(ctx),
		OrderType: in.OrderType,
		ProductId: in.ProductId,
		OrderSn:   orderSn,
		Money:     in.Money,
		Remark:    in.Remark,
		Status:    consts.OrderStatusNotPay,
	}).OmitEmptyData().Insert(); err != nil {
		return
	}

	// 发起三方支付，外部请求不放在本地事务中执行
	create, err := service.Pay().Create(ctx, payin.PayCreateInp{
		Subject:    subject,
		OrderSn:    orderSn,
		OrderGroup: consts.OrderGroupAdminOrder,
		PayType:    in.PayType,
		TradeType:  in.TradeType,
		PayAmount:  in.Money,
		ReturnUrl:  in.ReturnUrl,
	})
	if err != nil {
		// 已出支付单时保留业务订单以接收迟到通知；未出单的草稿仍可由后台调整或关闭。
		return nil, err
	}

	res.Order = create.Order
	return
}

// List 获取充值订单列表
func (s *sAdminOrder) List(ctx context.Context, in *adminin.OrderListInp) (list []*adminin.OrderListModel, totalCount int, err error) {
	mod := s.Model(ctx)

	// 查询业务订单号
	if in.OrderSn != "" {
		mod = mod.WhereLike(dao.AdminOrder.Columns().OrderSn, in.OrderSn)
	}

	// 查询状态
	if in.Status > 0 {
		mod = mod.Where(dao.AdminOrder.Columns().Status, in.Status)
	}

	// 查询创建时间
	if len(in.CreatedAt) == 2 {
		mod = mod.WhereBetween(dao.AdminOrder.Columns().CreatedAt, in.CreatedAt[0], in.CreatedAt[1])
	}

	// 查询商户订单号
	if in.PayLogOutTradeNo != "" {
		mod = mod.WhereLike(dao.PayLog.Columns().OutTradeNo, in.PayLogOutTradeNo)
	}

	if in.MemberId > 0 {
		mod = mod.Where(dao.AdminOrder.Columns().MemberId, in.MemberId)
	}

	// 下单用户筛选
	if len(in.ComplexMemberId) == 2 && len(in.ComplexMemberId[0]) > 0 {
		memberIds, err := service.AdminMember().GetComplexMemberIds(ctx, in.ComplexMemberId[0], in.ComplexMemberId[1])
		if err != nil {
			return nil, 0, err
		}
		if len(memberIds) == 0 {
			return nil, 0, nil
		}
		mod = mod.WhereIn(dao.AdminOrder.Columns().MemberId, memberIds)
	}

	mod = mod.LeftJoin(hgorm.GenJoinOnRelation(
		dao.AdminOrder.Table(), dao.AdminOrder.Columns().OrderSn, // 主表表名,关联条件
		dao.PayLog.Table(), "payLog", dao.PayLog.Columns().OrderSn, // 关联表表名,别名,关联条件
	)...)

	// 操作人摘要信息
	mod = mod.Hook(hook.MemberSummary)

	totalCount, err = mod.Clone().Count()
	if err != nil {
		return
	}

	if totalCount == 0 {
		return
	}

	// 关联表select
	fields, err := hgorm.GenJoinSelect(ctx, adminin.OrderListModel{}, &dao.AdminOrder, []*hgorm.Join{
		{Dao: &dao.PayLog, Alias: "payLog"},
	})

	if err != nil {
		return
	}

	if err = mod.Fields(fields).Page(in.Page, in.PerPage).OrderDesc(dao.AdminOrder.Columns().Id).Scan(&list); err != nil {
		return
	}
	// 服务端明确标记“渠道已支付但业务仍待付款”的订单，供管理端对账提示与补跑按钮使用。
	for _, row := range list {
		if row != nil && isReconcilePending(row.Status, row.PayStatus) {
			row.ReconcilePending = true
		}
	}
	return
}

// isReconcilePending 判断订单是否处于“渠道已支付但业务仍待付款”，需要人工对账或补跑入账。
func isReconcilePending(orderStatus, payStatus int) bool {
	return orderStatus == consts.OrderStatusNotPay && payStatus == consts.PayStatusOk
}

// Export 导出充值订单
func (s *sAdminOrder) Export(ctx context.Context, in *adminin.OrderListInp) (err error) {
	list, totalCount, err := s.List(ctx, in)
	if err != nil {
		return
	}

	// 字段的排序是依据tags的字段顺序，如果你不想使用默认的排序方式，可以直接定义 tags = []string{"字段名称", "字段名称2", ...}
	tags, err := convert.GetEntityDescTags(adminin.OrderExportModel{})
	if err != nil {
		return
	}

	var (
		fileName  = "导出充值订单-" + gctx.CtxId(ctx)
		sheetName = fmt.Sprintf("索引条件共%v行,共%v页,当前导出是第%v页,本页共%v行", totalCount, form.CalPageCount(totalCount, in.PerPage), in.Page, len(list))
		exports   []adminin.OrderExportModel
	)

	if err = gconv.Scan(list, &exports); err != nil {
		return
	}

	err = excel.ExportByStructs(ctx, tags, exports, fileName, sheetName)
	return
}

// Edit 后台可维护订单说明；未创建支付单的待付款订单可以调整金额或关闭。
func (s *sAdminOrder) Edit(ctx context.Context, in *adminin.OrderEditInp) (err error) {
	if err = validate.PreFilter(ctx, in); err != nil {
		return err
	}
	if in.Id > 0 {
		return s.adjustOrder(ctx, in.Id, in.Status, in)
	}
	operator := contexts.GetUserId(ctx)
	if operator <= 0 || in.MemberId <= 0 || (in.OrderType != "" && in.OrderType != consts.OrderTypeBalance) {
		return gerror.New("请指定有效的充值用户和订单类型")
	}
	members := service.AdminMember().FilterAuthModel(ctx, operator)
	if members == nil {
		return gerror.New("没有权限为该用户创建订单")
	}
	count, err := members.WherePri(in.MemberId).Count()
	if err != nil {
		return err
	}
	if count == 0 {
		return gerror.New("充值用户不存在或无权操作")
	}
	cols := dao.AdminOrder.Columns()
	_, err = dao.AdminOrder.Ctx(ctx).Data(g.Map{
		cols.MemberId: in.MemberId, cols.OrderSn: payment.GenOrderSn(ctx), cols.OrderType: consts.OrderTypeBalance,
		cols.Money: in.Money, cols.Status: consts.OrderStatusNotPay, cols.Remark: in.Remark,
	}).Insert()
	return err
}

// adjustOrder 与创建支付记录锁定同一订单。付款、入账和退款状态不能通过通用编辑接口重置。
func (s *sAdminOrder) adjustOrder(ctx context.Context, id int64, status int, edit *adminin.OrderEditInp) error {
	cols := dao.AdminOrder.Columns()
	return dao.AdminOrder.Transaction(ctx, func(ctx context.Context, _ gdb.TX) error {
		var order *entity.AdminOrder
		if err := s.Model(ctx).Where(cols.Id, id).LockUpdate().Scan(&order); err != nil {
			return err
		}
		if order == nil {
			return gerror.New("订单不存在或无权操作")
		}
		data := g.Map{}
		if edit != nil {
			if edit.MemberId != 0 && edit.MemberId != order.MemberId || edit.OrderSn != "" && edit.OrderSn != order.OrderSn {
				return gerror.New("收款用户和订单号不能修改")
			}
			data[cols.Remark], data[cols.RefundReason], data[cols.RejectRefundReason] = edit.Remark, edit.RefundReason, edit.RejectRefundReason
		}
		changeMoney := edit != nil && edit.Money != 0 && edit.Money != order.Money
		changeStatus := status != 0 && status != order.Status
		if changeMoney || changeStatus {
			if order.Status != consts.OrderStatusNotPay || changeStatus && status != consts.OrderStatusClose {
				return gerror.New("只有未出支付单的待付款订单可调金额或关闭，其他状态请使用支付或退款流程")
			}
			count, err := dao.PayLog.Ctx(ctx).Where(dao.PayLog.Columns().OrderSn, order.OrderSn).Count()
			if err != nil {
				return err
			}
			if count != 0 {
				return gerror.New("订单已关联支付记录，不能调整金额或付款状态")
			}
			if changeMoney {
				data[cols.Money] = edit.Money
			}
			if changeStatus {
				data[cols.Status] = status
			}
		}
		if len(data) == 0 {
			return nil
		}
		_, err := s.Model(ctx).Where(cols.Id, id).Data(data).Update()
		return err
	})
}

// Delete 删除充值订单
func (s *sAdminOrder) Delete(ctx context.Context, in *adminin.OrderDeleteInp) (err error) {
	_, err = s.Model(ctx).
		Where(dao.AdminOrder.Columns().Id, in.Id).
		Where(dao.AdminOrder.Columns().Status, consts.OrderStatusClose).
		Delete()
	return
}

// View 获取充值订单指定信息
func (s *sAdminOrder) View(ctx context.Context, in *adminin.OrderViewInp) (res *adminin.OrderViewModel, err error) {
	err = s.Model(ctx).Where(dao.AdminOrder.Columns().Id, in.Id).Scan(&res)
	return
}

// Status 更新充值订单状态
func (s *sAdminOrder) Status(ctx context.Context, in *adminin.OrderStatusInp) (err error) {
	if err = validate.PreFilter(ctx, in); err != nil {
		return err
	}
	return s.adjustOrder(ctx, in.Id, in.Status, nil)
}
