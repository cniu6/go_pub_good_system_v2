// Package qqpay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package qqpay

import (
	"context"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/qq"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gconv"
	"github.com/gogf/gf/v2/util/grand"
	"hotgo/internal/consts"
	"hotgo/internal/library/payment/notify"
	"hotgo/internal/library/payment/payerr"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/utility/convert"
)

func New(config *model.PayConfig) *qqPay {
	return &qqPay{
		config: config,
	}
}

type qqPay struct {
	config *model.PayConfig
}

// Refund 订单退款
func (h *qqPay) Refund(ctx context.Context, in payin.RefundInp) (res *payin.RefundModel, err error) {
	// 请求尚未发出，已确认没有产生退款，允许调用方安全回退本地余额。
	err = gerror.New("暂不支持QQ支付申请退款，如有疑问请联系管理员")
	return &payin.RefundModel{Rejected: true}, err
}

// Notify 异步通知
func (h *qqPay) Notify(ctx context.Context, in payin.NotifyInp) (res *payin.NotifyModel, err error) {
	notifyReq, err := qq.ParseNotifyToBodyMap(ghttp.RequestFromCtx(ctx).Request)
	if err != nil {
		return
	}

	// 验签操作
	ok, err := qq.VerifySign(h.config.QQPayApiKey, qq.SignType_MD5, notifyReq)
	if err != nil {
		return
	}

	if !ok {
		err = gerror.New("QQ支付验签不通过！")
		return
	}

	var notify *NotifyRequest
	if err = gconv.Scan(notifyReq, &notify); err != nil {
		return
	}

	if notify == nil {
		err = gerror.New("解析订单参数失败！")
		return
	}

	if notify.TradeState != "SUCCESS" {
		err = gerror.New("非交易支付成功状态，无需处理！")
		// 这里如果相对非交易支付成功状态进行处理，可自行调整此处逻辑
		// ...
		return
	}

	if notify.OutTradeNo == "" {
		err = gerror.New("订单中没有找到商户单号！")
		return
	}
	if notify.Appid == "" || notify.MchId == "" {
		err = gerror.New("订单中没有找到应用ID或商户号！")
		return
	}
	if notify.Appid != h.config.QQPayAppId || notify.MchId != h.config.QQPayMchId {
		err = gerror.New("QQ应用ID或商户号与当前配置不一致！")
		return
	}
	res = new(payin.NotifyModel)
	res.TransactionId = notify.TransactionId
	res.OutTradeNo = notify.OutTradeNo
	res.PayAt = gtime.New(notify.TimeEnd)
	res.AppId = notify.Appid
	res.MchId = notify.MchId
	res.TotalAmount = gconv.Float64(notify.TotalFee) / 100
	// cash_fee 为现金支付金额；coupon_fee 为代金券金额，不能作为实付金额。
	// 退款上限只取现金实付；显式 0 与缺失分开标记。
	res.ActualAmount = gconv.Float64(notify.CashFee) / 100
	if notify.CashFee != "" {
		res.HasRefundableAmount = true
		res.RefundableAmount = res.ActualAmount
	}
	return
}

// NotifyBindings 校验三方通知验签后的绑定信息与支付记录是否一致
func (h *qqPay) NotifyBindings(data *payin.NotifyModel, pay *entity.PayLog) error {
	if data == nil || pay == nil {
		return gerror.New("支付通知参数不完整")
	}
	if data.AppId == "" || data.MchId == "" ||
		data.AppId != h.config.QQPayAppId || data.MchId != h.config.QQPayMchId {
		return gerror.New("支付通知应用ID或商户号与当前配置不一致，拒绝处理")
	}
	if pay.PayType != consts.PayTypeQQPay || pay.MchId != h.config.QQPayMchId {
		return gerror.New("支付记录与当前QQ支付配置不一致，拒绝处理")
	}
	return notify.CheckAmount(data.TotalAmount, data.ActualAmount, pay.PayAmount)
}

// CreateOrder 创建订单。金额换算与交易方式校验属于确定性本地失败；下单后的错误无法确定渠道是否收单。
func (h *qqPay) CreateOrder(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error) {
	totalFen, err := convert.YuanToFen(in.Pay.PayAmount)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}
	client := GetClient(h.config)

	switch in.Pay.TradeType {
	case consts.TradeTypeQQWeb, consts.TradeTypeQQWap:
		bm := make(gopay.BodyMap)
		bm.
			Set("mch_id", h.config.QQPayMchId).
			Set("body", in.Pay.Subject).
			Set("out_trade_no", in.Pay.OutTradeNo).
			Set("notify_url", in.Pay.NotifyUrl).
			Set("nonce_str", grand.Letters(32)).
			Set("spbill_create_ip", in.Pay.CreateIp).
			Set("trade_type", "NATIVE"). // MICROPAY、APP、JSAPI、NATIVE
			Set("total_fee", totalFen)

		qqRsp, err := client.UnifiedOrder(ctx, bm)
		if err != nil {
			return nil, err
		}

		if qqRsp.ReturnCode != "SUCCESS" {
			err = gerror.New(qqRsp.ReturnMsg)
			return nil, err
		}

		if qqRsp.ResultCode != "SUCCESS" {
			err = gerror.New(qqRsp.ErrCodeDes)
			return nil, err
		}

		res = new(payin.CreateOrderModel)
		res.TradeType = in.Pay.TradeType
		res.PayURL = qqRsp.CodeUrl
		res.OutTradeNo = in.Pay.OutTradeNo

	default:
		err = payerr.NewUnsupported(gerror.Newf("暂未支持的交易方式：%v", in.Pay.TradeType).Error())
	}
	return
}

func GetClient(config *model.PayConfig) (client *qq.Client) {
	client = qq.NewClient(config.QQPayMchId, config.QQPayApiKey)

	// 打开Debug开关，输出日志，默认关闭
	if config.Debug {
		client.DebugSwitch = gopay.DebugOn
	}
	return
}
