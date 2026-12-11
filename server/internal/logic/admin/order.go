// Package admin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package admin

import (
	"context"
	"fmt"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/hgorm"
	"hotgo/internal/library/hgorm/handler"
	"hotgo/internal/library/hgorm/hook"
	"hotgo/internal/library/payment"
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

	// 同意退款：先在本地事务内原子扣减余额并置为退款中，
	// 事务提交后再调用三方退款（外部请求不能放在本地事务中）。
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
			Num:         -view.Money,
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
			// 外部退款已成功：保留余额扣减，仅修正订单状态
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
				Num:         view.Money,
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
		RefundMoney: view.Money,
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
	var models *entity.AdminOrder
	if err = s.Model(ctx).Where(dao.AdminOrder.Columns().OrderSn, in.Pay.OrderSn).Scan(&models); err != nil {
		return
	}

	if models == nil {
		err = gerror.New("订单不存在")
		return
	}

	if models.Status != consts.OrderStatusNotPay {
		// 已处理过的订单视为重复通知，直接返回成功保证幂等
		g.Log().Warningf(ctx, "订单[%v]已被处理，本次支付通知视为重复处理", in.Pay.OrderSn)
		return nil
	}

	// 三方通知金额必须覆盖订单金额，否则拒绝入账（容差 0.005 元）。
	// ActualAmount 来自已验签的回调报文，避免订单金额与支付记录金额不一致时多入账。
	const amountTolerance = 0.005
	if in.Pay.ActualAmount <= 0 || in.Pay.ActualAmount < models.Money-amountTolerance {
		err = gerror.Newf("支付金额[%v]小于订单金额[%v]，拒绝入账", in.Pay.ActualAmount, models.Money)
		return
	}

	var success bool
	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) (err error) {
		// 更新订单状态，条件更新保证并发下只有一个通知能执行入账
		result, err := s.Model(ctx).
			Where(dao.AdminOrder.Columns().Id, models.Id).
			Where(dao.AdminOrder.Columns().Status, consts.OrderStatusNotPay).
			Data(g.Map{
				dao.AdminOrder.Columns().Status: consts.OrderStatusDone,
			}).Update()
		if err != nil {
			return err
		}

		ret, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if ret == 0 {
			g.Log().Warningf(ctx, "订单[%v]已被并发处理，本次支付通知忽略", in.Pay.OrderSn)
			return nil
		}

		// 更新余额
		_, err = service.AdminCreditsLog().SaveBalance(ctx, &adminin.CreditsLogSaveBalanceInp{
			MemberId:    models.MemberId,
			AppId:       in.Pay.AppId,
			AddonsName:  in.Pay.AddonsName,
			CreditGroup: consts.CreditGroupBalanceRecharge,
			Num:         models.Money,
			MapId:       models.Id,
			Remark:      in.Pay.Subject,
		})
		if err != nil {
			return err
		}
		success = true
		return
	})

	if err != nil || !success {
		return
	}

	// 推送通知
	response := &websocket.WResponse{
		Event: "admin/order/notify",
		Data:  in.Pay,
	}

	simple.SafeGo(ctx, func(ctx context.Context) {
		websocket.SendToUser(consts.AppAdmin, in.Pay.MemberId, response)
	})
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

	err = mod.Fields(fields).Page(in.Page, in.PerPage).OrderDesc(dao.AdminOrder.Columns().Id).Scan(&list)
	return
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
