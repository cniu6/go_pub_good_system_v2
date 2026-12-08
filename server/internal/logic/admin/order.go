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

// AcceptRefund 受理申请退款
func (s *sAdminOrder) AcceptRefund(ctx context.Context, in *adminin.OrderAcceptRefundInp) (err error) {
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

	// 拒绝退款：仅更新订单状态
	if in.Status != consts.OrderStatusReturned {
		update := g.Map{
			dao.AdminOrder.Columns().Status:             in.Status,
			dao.AdminOrder.Columns().RejectRefundReason: in.RejectRefundReason,
		}
		_, err = s.Model(ctx).Where(dao.AdminOrder.Columns().Id, in.Id).Data(update).Update()
		return
	}

	// 同意退款：先在本地事务内原子扣减余额并置为退款中，
	// 事务提交后再调用三方退款（外部请求不能放在本地事务中）。
	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) (err error) {
		// 条件更新保证并发下只有一个请求能进入退款中状态
		result, err := s.Model(ctx).
			Where(dao.AdminOrder.Columns().Id, in.Id).
			Where(dao.AdminOrder.Columns().Status, consts.OrderStatusReturnRequest).
			Data(g.Map{dao.AdminOrder.Columns().Status: consts.OrderStatusReturning}).
			Update()
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return gerror.New("订单退款状态已被处理，请勿重复操作")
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
		if err != nil {
			return err
		}

		update := g.Map{
			dao.AdminOrder.Columns().RejectRefundReason: in.RejectRefundReason,
		}
		_, err = s.Model(ctx).Where(dao.AdminOrder.Columns().Id, in.Id).Data(update).Update()
		return
	})
	if err != nil {
		return
	}

	// 三方退款失败：补偿回滚本地扣减与订单状态，使订单可重新受理。
	// 若支付退款记录已存在（三方实际已退款，仅本地落库失败），则不能回退余额，
	// 只需把订单置为已退款并提示人工核对。
	compensate := func(compensateErr error) {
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
			_, e := s.Model(ctx).
				Where(dao.AdminOrder.Columns().Id, in.Id).
				Where(dao.AdminOrder.Columns().Status, consts.OrderStatusReturning).
				Data(g.Map{dao.AdminOrder.Columns().Status: consts.OrderStatusReturned}).
				Update()
			if e != nil {
				g.Log().Errorf(ctx, "订单[%v]三方退款记录已存在但订单状态修正失败，需人工核对 err:%+v", view.OrderSn, e)
			}
			return
		}
		if e := g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) (err error) {
			// 先加回余额
			_, err = service.AdminCreditsLog().SaveBalance(ctx, &adminin.CreditsLogSaveBalanceInp{
				MemberId:    view.MemberId,
				AppId:       contexts.GetModule(ctx),
				AddonsName:  contexts.GetAddonName(ctx),
				CreditGroup: consts.CreditGroupBalanceRefund,
				Num:         view.Money,
				MapId:       view.Id,
				Remark:      fmt.Sprintf("三方退款失败，余额回退:%v", in.Remark),
			})
			if err != nil {
				return err
			}
			// 仅回滚仍在处理中的订单，避免覆盖管理员的其他处理
			_, err = s.Model(ctx).
				Where(dao.AdminOrder.Columns().Id, in.Id).
				Where(dao.AdminOrder.Columns().Status, consts.OrderStatusReturning).
				Data(g.Map{dao.AdminOrder.Columns().Status: consts.OrderStatusReturnRequest}).
				Update()
			return
		}); e != nil {
			g.Log().Errorf(ctx, "订单[%v]三方退款失败后本地补偿失败，需人工核对 err:%+v", view.OrderSn, e)
		}
		g.Log().Warningf(ctx, "订单[%v]三方退款失败，已尝试回退本地余额与订单状态 err:%+v", view.OrderSn, compensateErr)
	}

	if _, err = service.PayRefund().Refund(ctx, &payin.PayRefundInp{
		OrderSn:     view.OrderSn,
		RefundMoney: view.Money,
		Reason:      view.RefundReason,
		Remark:      in.Remark,
	}); err != nil {
		compensate(err)
		return
	}

	// 三方退款成功：置为已退款
	_, err = s.Model(ctx).
		Where(dao.AdminOrder.Columns().Id, in.Id).
		Where(dao.AdminOrder.Columns().Status, consts.OrderStatusReturning).
		Data(g.Map{dao.AdminOrder.Columns().Status: consts.OrderStatusReturned}).
		Update()
	return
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

	_, err = s.Model(ctx).Where(dao.AdminOrder.Columns().Id, in.Id).Data(update).Update()
	return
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
		websocket.SendToUser(in.Pay.MemberId, response)
	})
	return
}

// Create 创建充值订单
func (s *sAdminOrder) Create(ctx context.Context, in *adminin.OrderCreateInp) (res *adminin.OrderCreateModel, err error) {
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
		// 支付发起失败，删除已创建的订单，避免残留无效订单
		_, _ = s.Model(ctx).Where(dao.AdminOrder.Columns().OrderSn, orderSn).Delete()
		return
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

// Edit 修改/新增充值订单
// 充值订单只允许后台管理员调整；普通用户没有该路由权限，且此处再按数据范围过滤一次。
// 已生成三方支付单的订单不允许修改金额或收款人，避免小额支付被按改后的大额入账。
func (s *sAdminOrder) Edit(ctx context.Context, in *adminin.OrderEditInp) (err error) {
	cols := dao.AdminOrder.Columns()
	if in.Id > 0 {
		var order *entity.AdminOrder
		if err = s.Model(ctx).Where(cols.Id, in.Id).Scan(&order); err != nil {
			return
		}
		if order == nil {
			err = gerror.New("订单不存在或无权操作")
			return
		}

		// 支付记录生成后，金额、币种、收款人必须与支付单保持一致，只允许调整备注、退款说明和订单状态
		if in.Money != 0 && in.Money != order.Money {
			err = gerror.New("订单已关联支付记录，不允许修改金额")
			return
		}
		if in.MemberId != 0 && in.MemberId != order.MemberId {
			err = gerror.New("订单已关联支付记录，不允许修改收款用户")
			return
		}
		if in.OrderSn != "" && in.OrderSn != order.OrderSn {
			err = gerror.New("订单号不允许修改")
			return
		}

		data := g.Map{
			cols.Remark:             in.Remark,
			cols.RefundReason:       in.RefundReason,
			cols.RejectRefundReason: in.RejectRefundReason,
		}
		if in.Status > 0 {
			data[cols.Status] = in.Status
		}
		_, err = s.Model(ctx).Where(cols.Id, in.Id).Data(data).Update()
		return
	}

	// 新增：由服务端生成订单号，状态固定为待付款
	in.Status = consts.OrderStatusNotPay
	in.OrderSn = ""
	_, err = s.Model(ctx, &handler.Option{FilterAuth: false}).
		FieldsEx(cols.Id).
		Data(in).OmitEmptyData().Insert()
	return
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
	if in.Id <= 0 {
		err = gerror.New("ID不能为空")
		return
	}

	if in.Status <= 0 {
		err = gerror.New("状态不能为空")
		return
	}

	if !validate.InSlice(consts.StatusSlice, in.Status) {
		err = gerror.New("状态不正确")
		return
	}

	_, err = s.Model(ctx).Where(dao.AdminOrder.Columns().Id, in.Id).Data(g.Map{
		dao.AdminOrder.Columns().Status: in.Status,
	}).Update()
	return
}
