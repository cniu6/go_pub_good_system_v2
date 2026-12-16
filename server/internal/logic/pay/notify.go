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

	// 支付日志 actual_amount 同时作为入账覆盖判断和退款上限，取更保守的渠道可退资金金额：
	// 支付宝实收、微信/QQ买家实付。字段缺失时沿用实付；显式 0 则保留 0 待核对，不猜全额。
	settledAmount := data.ActualAmount
	if data.HasRefundableAmount && data.RefundableAmount < settledAmount {
		settledAmount = data.RefundableAmount
	}

	if models.PayStatus != consts.PayStatusWait {
		// 已支付成功的记录允许补跑业务回调（回调实现需保证幂等），
		// 避免首次回调失败后支付平台重试被"已处理"拦截导致已支付未入账
		if models.PayStatus == consts.PayStatusOk {
			if models.TransactionId != data.TransactionId || models.ActualAmount != settledAmount {
				return nil, gerror.New("重复通知与已处理支付记录不一致，请核对渠道交易")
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
	models.ActualAmount = settledAmount
	models.PayIp = in.ClientIP
	models.TraceIds = gjson.New(traceIds)

	cols := dao.PayLog.Columns()
	result, err := s.Model(ctx).Where(cols.Id, models.Id).Where(cols.PayStatus, consts.PayStatusWait).
		Data(g.Map{
			cols.TransactionId: models.TransactionId, cols.PayStatus: models.PayStatus,
			cols.PayAt: models.PayAt, cols.PayIp: models.PayIp, cols.TraceIds: models.TraceIds,
			cols.ActualAmount: models.ActualAmount, // 全额优惠产生的零实付也必须写入。
		}).Update()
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
		if stored == nil || stored.PayStatus != consts.PayStatusOk || stored.TransactionId != data.TransactionId || stored.ActualAmount != settledAmount {
			return nil, gerror.New("并发通知与已处理支付记录不一致，请核对渠道交易")
		}
		models = stored
	}

	// 回调业务（同步执行，失败返回错误交由支付平台重试）
	err = payment.NotifyCall(ctx, &payin.NotifyCallFuncInp{Pay: models})
	return
}
