// Package payment
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package payment

import (
	"context"
	"errors"
	"fmt"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/payment/alipay"
	"hotgo/internal/library/payment/payerr"
	"hotgo/internal/library/payment/qqpay"
	"hotgo/internal/library/payment/wxpay"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/utility/validate"

	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/grand"
)

// LocalCreateFailure 与 UnsupportedPayRequest 复用 payerr 中的类型标记，
// 渠道实现可在发起请求前返回这些标记，业务层只依据类型判断，绝不根据错误文本猜测。
type LocalCreateFailure = payerr.Local

type UnsupportedPayRequest = payerr.Unsupported

// IsLocalCreateFailure 只依据类型判断，不根据错误文本猜测渠道结果。
func IsLocalCreateFailure(err error) bool {
	if err == nil {
		return false
	}
	var local *payerr.Local
	if errors.As(err, &local) {
		return true
	}
	var unsupported *payerr.Unsupported
	return errors.As(err, &unsupported)
}

// RefundableFunds 返回支付日志可用于退款的资金金额。
// 新记录使用渠道明确提供的可退金额；迁移前历史记录为空时回退到原实付字段。
func RefundableFunds(pay *entity.PayLog) float64 {
	if pay == nil {
		return 0
	}
	if pay.RefundableAmount != nil {
		return *pay.RefundableAmount
	}
	return pay.ActualAmount
}

// IsSupportedTradeType 判断交易方式是否被当前渠道支持（本地可确定，不访问渠道）。
func IsSupportedTradeType(payType, tradeType string) bool {
	// 只列各渠道 CreateOrder 实际实现的交易方式，避免前置校验通过后仍返回本地错误。
	switch payType {
	case consts.PayTypeAliPay:
		return tradeType == consts.TradeTypeAliScan || tradeType == consts.TradeTypeAliWeb || tradeType == consts.TradeTypeAliWap
	case consts.PayTypeWxPay:
		return tradeType == consts.TradeTypeWxScan || tradeType == consts.TradeTypeWxMP ||
			tradeType == consts.TradeTypeWxMini || tradeType == consts.TradeTypeWxH5
	case consts.PayTypeQQPay:
		return tradeType == consts.TradeTypeQQWeb || tradeType == consts.TradeTypeQQWap
	}
	return false
}

// PayClient 支付客户端
type PayClient interface {
	// CreateOrder 创建订单
	CreateOrder(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error)
	// Notify 异步通知
	Notify(ctx context.Context, in payin.NotifyInp) (res *payin.NotifyModel, err error)
	// NotifyBindings 校验三方通知、支付记录与当前配置是否指向同一笔支付
	NotifyBindings(data *payin.NotifyModel, pay *entity.PayLog) error
	// Refund 订单退款
	Refund(ctx context.Context, in payin.RefundInp) (res *payin.RefundModel, err error)
}

func New(name ...string) PayClient {
	var (
		payType = consts.PayTypeWxPay
		client  PayClient
	)

	if len(name) > 0 && name[0] != "" {
		payType = name[0]
	}

	switch payType {
	case consts.PayTypeAliPay:
		client = alipay.New(config)
	case consts.PayTypeWxPay:
		client = wxpay.New(config)
	case consts.PayTypeQQPay:
		client = qqpay.New(config)
	default:
		panic(fmt.Sprintf("暂不支持的支付方式:%v", payType))
	}
	return client
}

// GenOrderSn 生成业务订单号
func GenOrderSn(ctx context.Context) string {
	orderSn := fmt.Sprintf("HG@%v%v", gtime.Now().Format("YmdHis"), grand.S(4))
	count, err := dao.PayLog.Ctx(ctx).Where(dao.PayLog.Columns().OrderSn, orderSn).Count()
	if err != nil {
		panic(fmt.Sprintf("payment.GenOrderSn err:%+v", err))
	}
	if count > 0 {
		return GenOrderSn(ctx)
	}
	return orderSn
}

// GenOutTradeNo 生成商户订单号
func GenOutTradeNo(ctx context.Context) string {
	outTradeNo := fmt.Sprintf("%v%v", gtime.Now().Format("YmdHis"), grand.N(10000000, 99999999))
	count, err := dao.PayLog.Ctx(ctx).Where(dao.PayLog.Columns().OutTradeNo, outTradeNo).Count()
	if err != nil {
		panic(fmt.Sprintf("payment.GenOutTradeNo err:%+v", err))
	}
	if count > 0 {
		return GenOutTradeNo(ctx)
	}
	return outTradeNo
}

// GenRefundSn 生成退款订单号
func GenRefundSn(ctx context.Context) string {
	outTradeNo := fmt.Sprintf("%v%v", gtime.Now().Format("YmdHis"), grand.N(10000, 99999))
	count, err := dao.PayRefund.Ctx(ctx).Where(dao.PayRefund.Columns().RefundTradeNo, outTradeNo).Count()
	if err != nil {
		panic(fmt.Sprintf("payment.GenRefundSn err:%+v", err))
	}
	if count > 0 {
		return GenRefundSn(ctx)
	}
	return outTradeNo
}

// AutoTradeType 根据userAgent自动识别交易方式，在实际支付场景中你可以手动调整识别规则
func AutoTradeType(payType, userAgent string) (tradeType string) {
	isMobile := validate.IsMobileVisit(userAgent)
	switch payType {
	case consts.PayTypeAliPay:
		if isMobile {
			return consts.TradeTypeAliWap
		}
		return consts.TradeTypeAliWeb
	case consts.PayTypeWxPay:
		if isMobile {
			if validate.IsWxBrowserVisit(userAgent) {
				return consts.TradeTypeWxMP
			}

			if validate.IsWxMiniProgramVisit(userAgent) {
				return consts.TradeTypeWxMini
			}

			return consts.TradeTypeWxH5
		}
		return consts.TradeTypeWxScan
	case consts.PayTypeQQPay:
		if isMobile {
			return consts.TradeTypeQQWap
		}
		return consts.TradeTypeQQWeb
	default:
	}
	return
}
