// Package payin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package payin

import (
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/gogf/gf/v2/os/gtime"
	officialJs "github.com/silenceper/wechat/v2/officialaccount/js"
	"hotgo/internal/model/entity"
)

// 和功能库[payment]包的通用输入/输出

// CreateOrderInp 统一创建订单入口
type CreateOrderInp struct {
	Pay *entity.PayLog
}

type CreateOrderModel struct {
	TradeType  string `json:"tradeType"     description:"交易类型"`
	PayURL     string `json:"payURL"        description:"支付地址"`
	OutTradeNo string `json:"outTradeNo"    description:"商户订单号"`
	JsApi      *JSAPI `json:"jsApi"         description:"jsapi支付参数"`
}

type JSAPI struct {
	Config *officialJs.Config     `json:"config" description:"js初始化配置"`
	Params *wechat.JSAPIPayParams `json:"params" description:"支付参数"`
}

// NotifyInp 统一异步通知处理入口
type NotifyInp struct {
}

type NotifyModel struct {
	OutTradeNo    string      `json:"outTradeNo"    description:"商户订单号"`
	TransactionId string      `json:"transactionId" description:"交易号"`
	PayAt         *gtime.Time `json:"payAt"         description:"支付时间"`
	// ActualAmount 是渠道确认的实付金额（买家实际支付/商家实际入账口径见各渠道实现），
	// 用于充值入账是否覆盖订单金额的判断；优惠时可能小于订单总额。
	ActualAmount float64 `json:"actualAmount"  description:"渠道实付金额"`
	// RefundableAmount 是可用于退款上限的资金金额（商家实收口径）。
	// 支付宝 receipt_amount、微信 payer_total、QQ cash_fee；绝不回退到订单总额。
	RefundableAmount float64 `json:"refundableAmount" description:"渠道可退资金金额"`
	// HasRefundableAmount 区分渠道字段缺失与显式零：缺失时不能把支付日志实付改为 0。
	HasRefundableAmount bool `json:"-" description:"渠道是否提供了可退资金字段"`
	// 以下字段均来自验签/解密后的三方通知，仅用于回调绑定与金额校验
	AppId       string  `json:"appId"       description:"三方应用ID"`
	MchId       string  `json:"mchId"       description:"三方商户号"`
	TotalAmount float64 `json:"totalAmount" description:"三方订单总金额"`
}

// NotifyCallFuncInp 异步通知回调，用于异步通知验签通过后回调到具体的业务中
type NotifyCallFuncInp struct {
	Pay *entity.PayLog
}

// RefundInp 统一退款处理入口
type RefundInp struct {
	Pay         *entity.PayLog
	RefundMoney float64 `json:"refundMoney"   dc:"退款金额"`
	RefundSn    string  `json:"refundSn"      dc:"退款单号"`
	Reason      string  `json:"reason"        dc:"申请退款原因"`
	Remark      string  `json:"remark"        dc:"退款备注"`
}

type RefundModel struct {
	// Rejected 仅在确认未发出退款请求或平台明确拒绝时为 true；超时不代表失败。
	Rejected bool `json:"-"`
}
