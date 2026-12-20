// Package pay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package pay

// 异步通知

import (
	"context"
	"github.com/gogf/gf/v2/encoding/gjson"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gctx"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/payment"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"
)

// RegisterNotifyCall 注册支付成功回调方法
func (s *sPay) RegisterNotifyCall() {
	payment.RegisterNotifyCallMap(map[string]payment.NotifyCallFunc{
		consts.OrderGroupAdminOrder: service.AdminOrder().PayNotify, // 后台充值订单
	})
}

// Notify 异步通知
func (s *sPay) Notify(ctx context.Context, in *payin.PayNotifyInp) (res *payin.PayNotifyModel, err error) {
	client := payment.New(in.PayType)
	data, err := client.Notify(ctx, payin.NotifyInp{})
	if err != nil {
		return nil, err
	}
	return s.applyNotification(ctx, in, client, data)
}

// applyNotification 仅处理渠道已验签的通知；它不是独立的 HTTP 入口。
func (s *sPay) applyNotification(ctx context.Context, in *payin.PayNotifyInp, client payment.PayClient, data *payin.NotifyModel) (res *payin.PayNotifyModel, err error) {
	if data == nil || data.OutTradeNo == "" || data.TransactionId == "" {
		return nil, gerror.New("支付通知缺少商户单号或渠道交易号")
	}
	var models *entity.PayLog
	if err = s.Model(ctx).Where(dao.PayLog.Columns().OutTradeNo, data.OutTradeNo).Scan(&models); err != nil {
		return
	}

	if models == nil {
		err = gerror.Newf("商户订单号[%v]不存在支付记录，请检查", data.OutTradeNo)
		return
	}

	// 回调路径、商户单号、支付方式、商户/应用配置及三方订单总金额必须全部匹配，
	// 实付金额必须合法且不高于总金额；任一不符时不得更新支付状态或执行业务回调。
	if err = payment.CheckNotify(client, in.PayType, data, models); err != nil {
		return
	}

	// actual_amount 始终保存买家实付，作为充值入账覆盖判断；退款净额单独保存到
	// refundable_amount。支付宝 receipt_amount 可能低于 buyer_pay_amount，二者不能取小后混用。
	if models.PayStatus != consts.PayStatusWait {
		// 已支付成功的记录允许补跑业务回调（回调实现需保证幂等），
		// 避免首次回调失败后支付平台重试被"已处理"拦截导致已支付未入账。
		if models.PayStatus == consts.PayStatusOk {
			if models.TransactionId != data.TransactionId {
				return nil, gerror.New("重复通知与已处理支付记录不一致，请核对渠道交易")
			}
			if err = s.reconcileNotifiedAmounts(ctx, models, data); err != nil {
				return nil, err
			}
			err = payment.NotifyCall(ctx, &payin.NotifyCallFuncInp{Pay: models})
			return
		}
		err = gerror.Newf("商户订单号[%v]已被处理，请勿重复操作", data.OutTradeNo)
		return
	}

	var traceIds []string
	if models.TraceIds != nil {
		if err = models.TraceIds.Scan(&traceIds); err != nil {
			return
		}
	}
	traceIds = append(traceIds, gctx.CtxId(ctx))

	models.TransactionId = data.TransactionId
	models.PayStatus = consts.PayStatusOk
	models.PayAt = data.PayAt
	models.ActualAmount = data.ActualAmount // 全额优惠产生的零实付也必须写入。
	models.PayIp = in.ClientIP
	models.TraceIds = gjson.New(traceIds)

	cols := dao.PayLog.Columns()
	payData := g.Map{
		cols.TransactionId: models.TransactionId, cols.PayStatus: models.PayStatus,
		cols.PayAt: models.PayAt, cols.PayIp: models.PayIp, cols.TraceIds: models.TraceIds,
		cols.ActualAmount: models.ActualAmount,
	}
	if data.HasRefundableAmount {
		refundableAmount := data.RefundableAmount
		models.RefundableAmount = &refundableAmount
		payData[cols.RefundableAmount] = refundableAmount
	}
	result, err := s.Model(ctx).Where(cols.Id, models.Id).Where(cols.PayStatus, consts.PayStatusWait).
		Data(payData).Update()
	if err != nil {
		return
	}

	ret, err := result.RowsAffected()
	if err != nil {
		return
	}

	if ret == 0 {
		// 另一份通知可能已写入支付记录，但业务入账尚未成功；按数据库中的结果补跑幂等回调。
		var stored *entity.PayLog
		if err = s.Model(ctx).Where(cols.Id, models.Id).Scan(&stored); err != nil {
			return nil, err
		}
		if stored == nil || stored.PayStatus != consts.PayStatusOk || stored.TransactionId != data.TransactionId {
			return nil, gerror.New("并发通知与已处理支付记录不一致，请核对渠道交易")
		}
		if err = s.reconcileNotifiedAmounts(ctx, stored, data); err != nil {
			return nil, gerror.Wrap(err, "并发通知支付金额核对失败")
		}
		models = stored
	}

	// 回调业务（同步执行，失败返回错误交由支付平台重试）
	err = payment.NotifyCall(ctx, &payin.NotifyCallFuncInp{Pay: models})
	return
}

// notifiedAmountsMatch 允许升级前将可退款金额误存入 actual_amount 的记录，
// 仅在验签通知明确同时给出买家实付与较低退款金额时识别并修复该历史折叠值。
func notifiedAmountsMatch(pay *entity.PayLog, data *payin.NotifyModel) bool {
	if pay == nil || data == nil {
		return false
	}
	if pay.ActualAmount != data.ActualAmount {
		if pay.RefundableAmount != nil || !data.HasRefundableAmount ||
			data.RefundableAmount >= data.ActualAmount || pay.ActualAmount != data.RefundableAmount {
			return false
		}
	}
	return !data.HasRefundableAmount || pay.RefundableAmount == nil || *pay.RefundableAmount == data.RefundableAmount
}

// reconcileNotifiedAmounts 修复历史折叠金额或补存可退款金额；通知交易号和金额已通过验签与绑定校验。
func (s *sPay) reconcileNotifiedAmounts(ctx context.Context, pay *entity.PayLog, data *payin.NotifyModel) error {
	if !notifiedAmountsMatch(pay, data) {
		return gerror.New("重复通知与已处理支付记录金额不一致，请核对渠道交易")
	}
	actualChanged := pay.ActualAmount != data.ActualAmount
	refundableMissing := data.HasRefundableAmount && pay.RefundableAmount == nil
	if !actualChanged && !refundableMissing {
		return nil
	}

	cols := dao.PayLog.Columns()
	updates := g.Map{}
	if actualChanged {
		updates[cols.ActualAmount] = data.ActualAmount
	}
	if refundableMissing {
		updates[cols.RefundableAmount] = data.RefundableAmount
	}
	result, err := s.Model(ctx).
		Where(cols.Id, pay.Id).
		Where(cols.PayStatus, consts.PayStatusOk).
		Where(cols.TransactionId, data.TransactionId).
		Where(cols.ActualAmount, pay.ActualAmount).
		Data(updates).Update()
	if err != nil {
		return gerror.Wrap(err, "修正支付金额口径失败")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return gerror.Wrap(err, "读取支付金额修正结果失败")
	}
	if affected != 1 {
		var latest *entity.PayLog
		if err = s.Model(ctx).Where(cols.Id, pay.Id).Scan(&latest); err != nil {
			return err
		}
		if latest == nil || latest.PayStatus != consts.PayStatusOk || latest.TransactionId != data.TransactionId ||
			!notifiedAmountsMatch(latest, data) {
			return gerror.New("支付金额记录并发变化，请核对渠道交易")
		}
		pay.ActualAmount = latest.ActualAmount
		pay.RefundableAmount = latest.RefundableAmount
		return nil
	}
	pay.ActualAmount = data.ActualAmount
	if data.HasRefundableAmount {
		refundableAmount := data.RefundableAmount
		pay.RefundableAmount = &refundableAmount
	}
	return nil
}
