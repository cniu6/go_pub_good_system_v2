// Package alipay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package alipay

import (
	"context"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gfile"
	"github.com/gogf/gf/v2/util/gconv"
	"hotgo/internal/consts"
	"hotgo/internal/library/payment/notify"
	"hotgo/internal/library/payment/payerr"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
)

func New(config *model.PayConfig) *aliPay {
	return &aliPay{
		config: config,
	}
}

type aliPay struct {
	config *model.PayConfig
}

// Refund 订单退款
func (h *aliPay) Refund(ctx context.Context, in payin.RefundInp) (res *payin.RefundModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		return &payin.RefundModel{Rejected: true}, gerror.Wrap(err, "支付宝退款客户端初始化失败，未提交退款请求")
	}

	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", in.Pay.OutTradeNo).
		Set("refund_amount", in.RefundMoney).
		Set("out_request_no", in.RefundSn).
		Set("refund_reason", in.Remark)

	refund, err := client.TradeRefund(ctx, bm)
	if err != nil {
		return nil, gerror.Wrap(err, "支付宝退款请求结果未确认，请核对支付平台后处理")
	}
	rejected, responseErr := checkRefundResponse(refund)
	if responseErr != nil {
		return &payin.RefundModel{Rejected: rejected}, responseErr
	}
	return &payin.RefundModel{}, nil
}

// checkRefundResponse 将支付宝退款响应映射为明确的受理状态。
// fund_change=N 也可能是幂等重放，不能据此确认“未退款”；仅把交易不存在分类为确定拒绝。
func checkRefundResponse(refund *alipay.TradeRefundResponse) (rejected bool, err error) {
	if refund == nil || refund.Response == nil {
		return false, gerror.New("支付宝退款响应为空，退款结果未确认，请核对支付平台后处理")
	}
	response := refund.Response
	switch response.Code {
	case "":
		return false, gerror.New("支付宝退款响应缺少业务结果码，退款结果未确认，请核对支付平台后处理")
	case "10000":
	default:
		if response.Code == "40004" && response.SubCode == "ACQ.TRADE_NOT_EXIST" {
			return true, gerror.Newf("支付宝确认原交易不存在，退款请求未受理(code:%s subCode:%s)", response.Code, response.SubCode)
		}
		return false, gerror.Newf("支付宝返回业务错误，退款结果未确认(code:%s subCode:%s subMsg:%s)，请核对支付平台后处理",
			response.Code, response.SubCode, response.SubMsg)
	}
	if response.FundChange != "Y" {
		return false, gerror.Newf("支付宝未确认本次退款资金变化(fund_change:%s)，退款结果未确认，请核对支付平台后处理",
			response.FundChange)
	}
	return false, nil
}

// Notify 异步通知
func (h *aliPay) Notify(ctx context.Context, in payin.NotifyInp) (res *payin.NotifyModel, err error) {
	notifyReq, err := alipay.ParseNotifyToBodyMap(ghttp.RequestFromCtx(ctx).Request)
	if err != nil {
		return
	}

	// 支付宝异步通知验签（公钥证书模式）
	ok, err := alipay.VerifySignWithCert(h.config.AliPayCertPublicKeyRSA2, notifyReq)
	if err != nil {
		return
	}

	if !ok {
		err = gerror.New("支付宝验签不通过！")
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
	if notify.TradeStatus != "TRADE_SUCCESS" {
		err = gerror.New("非交易支付成功状态，无需处理！")
		// 这里如果相对非交易支付成功状态进行处理，可自行调整此处逻辑
		// ...
		return
	}
	if notify.OutTradeNo == "" {
		err = gerror.New("订单中没有找到商户单号！")
		return
	}
	if notify.AppId == "" {
		err = gerror.New("订单中没有找到应用ID！")
		return
	}
	if notify.AppId != h.config.AliPayAppId {
		err = gerror.New("支付宝应用ID与当前配置不一致！")
		return
	}

	res = mapNotifyAmounts(notify)
	return
}

// mapNotifyAmounts 将已验签的支付宝通知金额映射为明确的资金口径。
// buyer_pay_amount 缺失时按零实付保守处理，不把订单总额冒充买家实付；receipt_amount 是商家实收，两者不可混用.
func mapNotifyAmounts(notify *NotifyRequest) *payin.NotifyModel {
	res := &payin.NotifyModel{
		TransactionId: notify.TradeNo,
		OutTradeNo:    notify.OutTradeNo,
		PayAt:         notify.GmtPayment,
		AppId:         notify.AppId,
		TotalAmount:   gconv.Float64(notify.TotalAmount),
	}
	// 空 buyer_pay_amount 映射为零实付，支付会留在已支付待核对状态，不会自动入账。
	res.ActualAmount = gconv.Float64(notify.BuyerPayAmount)
	// 退款上限只取商家实收；显式 0 与缺失分开标记，缺失时不假定全额也不覆盖实付。
	if notify.ReceiptAmount != "" {
		res.HasRefundableAmount = true
		res.RefundableAmount = gconv.Float64(notify.ReceiptAmount)
	}
	return res
}

// NotifyBindings 校验三方通知验签后的绑定信息与支付记录是否一致
func (h *aliPay) NotifyBindings(data *payin.NotifyModel, pay *entity.PayLog) error {
	if data == nil || pay == nil {
		return gerror.New("支付通知参数不完整")
	}
	if data.AppId == "" || data.AppId != h.config.AliPayAppId {
		return gerror.New("支付通知应用ID与当前配置不一致，拒绝处理")
	}
	if pay.PayType != consts.PayTypeAliPay || pay.MchId != h.config.AliPayAppId {
		return gerror.New("支付记录与当前支付宝配置不一致，拒绝处理")
	}
	return notify.CheckAmount(data.TotalAmount, data.ActualAmount, pay.PayAmount)
}

// CreateOrder 创建订单。客户端初始化、金额校验和页面支付参数生成都在本地完成，
// 此时尚未向支付宝发出下单请求，失败属于确定性本地失败，可选为 payerr.Local。
func (h *aliPay) CreateOrder(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}

	// 设置回调地址
	client.SetReturnUrl(in.Pay.ReturnUrl).SetNotifyUrl(in.Pay.NotifyUrl)

	switch in.Pay.TradeType {
	case consts.TradeTypeAliScan, consts.TradeTypeAliWeb:
		return h.scan(ctx, in)
	case consts.TradeTypeAliWap:
		return h.wap(ctx, in)
	default:
		err = payerr.NewUnsupported(gerror.Newf("暂未支持的交易方式：%v", in.Pay.TradeType).Error())
	}
	return
}

func GetClient(config *model.PayConfig) (client *alipay.Client, err error) {
	client, err = alipay.NewClient(config.AliPayAppId, gfile.GetContents(config.AliPayPrivateKey), true)
	if err != nil {
		err = gerror.Newf("创建支付宝客户端失败：%+v", err.Error())
		return
	}

	// 打开Debug开关，输出日志，默认关闭
	if config.Debug {
		client.DebugSwitch = gopay.DebugOn
	}

	client.SetLocation(alipay.LocationShanghai) // 设置时区，不设置或出错均为默认服务器时间

	// 证书路径
	err = client.SetCertSnByPath(config.AliPayAppCertPublicKey, config.AliPayRootCert, config.AliPayCertPublicKeyRSA2)
	return
}

// scan 扫码支付
func (h *aliPay) scan(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}

	// 设置回调地址
	client.SetReturnUrl(in.Pay.ReturnUrl).SetNotifyUrl(in.Pay.NotifyUrl)

	bm := make(gopay.BodyMap)
	bm.Set("subject", in.Pay.Subject).
		Set("out_trade_no", in.Pay.OutTradeNo).
		Set("total_amount", in.Pay.PayAmount)

	// TradePagePay 只在本地生成带签名的跳转地址，不发出下单请求，错误均为本地确定性失败。
	payUrl, err := client.TradePagePay(ctx, bm)
	if err != nil {
		if bizErr, ok := alipay.IsBizError(err); ok {
			return nil, payerr.WrapLocal(bizErr)
		}
		return nil, payerr.WrapLocal(err)
	}

	res = new(payin.CreateOrderModel)
	res.TradeType = in.Pay.TradeType
	res.PayURL = payUrl
	res.OutTradeNo = in.Pay.OutTradeNo
	return
}

func (h *aliPay) wap(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}

	// 设置回调地址
	client.SetReturnUrl(in.Pay.ReturnUrl).SetNotifyUrl(in.Pay.NotifyUrl)

	bm := make(gopay.BodyMap)
	bm.Set("subject", in.Pay.Subject).
		Set("out_trade_no", in.Pay.OutTradeNo).
		Set("total_amount", in.Pay.PayAmount).
		Set("product_code", "QUICK_WAP_WAY")

	// TradeWapPay 同样只在本地生成带签名的跳转地址，不发出下单请求。
	payUrl, err := client.TradeWapPay(ctx, bm)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}

	res = new(payin.CreateOrderModel)
	res.TradeType = in.Pay.TradeType
	res.PayURL = payUrl
	res.OutTradeNo = in.Pay.OutTradeNo
	return
}
