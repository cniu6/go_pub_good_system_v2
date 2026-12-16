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
	"hotgo/internal/library/payment/qqpay"
	"hotgo/internal/library/payment/wxpay"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/utility/validate"

	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/grand"
)

// LocalCreateFailure 表示在向渠道发出任何请求之前就能确认的本地错误。
// 只有此类错误才允许业务草稿回到可编辑状态；渠道结果未知时绝不返回该标记。
type LocalCreateFailure struct{ Err error }

func (e *LocalCreateFailure) Error() string {
	if e == nil || e.Err == nil {
		return "本地下单失败"
	}
	return e.Err.Error()
}

func (e *LocalCreateFailure) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// UnsupportedPayRequest 表示支付方式或交易方式不受支持，属于本地确定性失败。
type UnsupportedPayRequest struct{ Reason string }

func (e *UnsupportedPayRequest) Error() string {
	if e == nil {
		return "不支持的支付请求"
	}
	return e.Reason
}

// IsLocalCreateFailure 只依据类型判断，不根据错误文本猜测渠道结果。
func IsLocalCreateFailure(err error) bool {
	if err == nil {
		return false
	}
	var local *LocalCreateFailure
	if errors.As(err, &local) {
		return true
	}
	var unsupported *UnsupportedPayRequest
	return errors.As(err, &unsupported)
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
