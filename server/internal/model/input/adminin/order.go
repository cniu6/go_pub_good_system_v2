// Package adminin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package adminin

import (
	"context"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/dict"
	"hotgo/internal/library/hgorm/hook"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/form"
	"hotgo/internal/model/input/payin"
	"hotgo/utility/convert"
)

// OrderAcceptRefundInp 受理申请退款
type OrderAcceptRefundInp struct {
	Id                 int64  `json:"id" v:"required#ID不能为空"  dc:"ID"`
	RejectRefundReason string `json:"rejectRefundReason"         dc:"拒绝退款原因"`
	Status             int64  `json:"status"                     dc:"状态"`
	Remark             string `json:"remark"                     dc:"退款备注"`
}

func (in *OrderAcceptRefundInp) Filter(ctx context.Context) (err error) {
	if !dict.HasOptionKey(consts.OrderAcceptRefundOptions, in.Status) {
		err = gerror.Newf("订单状态不正确")
		return
	}

	if in.Status == consts.OrderStatusReturnReject && in.Remark == "" {
		in.Remark = "退款申请被拒绝"
	}
	return
}

type OrderAcceptRefundModel struct {
}

// OrderApplyRefundInp 申请退款
type OrderApplyRefundInp struct {
	Id           int64  `json:"id" v:"required#ID不能为空"                     dc:"ID"`
	RefundReason string `json:"refundReason"  v:"required#退款原因不能为空"      dc:"退款原因"`
}

func (in *OrderApplyRefundInp) Filter(ctx context.Context) (err error) {
	return
}

type OrderApplyRefundModel struct {
}

// OrderCreateInp 创建充值订单
type OrderCreateInp struct {
	PayType   string  `json:"payType"        dc:"支付方式"`
	TradeType string  `json:"tradeType"      dc:"交易类型"`
	OrderType string  `json:"orderType"      dc:"订单类型"`
	ProductId int64   `json:"productId"      dc:"产品id"`
	Money     float64 `json:"money"          dc:"充值金额"`
	Remark    string  `json:"remark"         dc:"备注"`
	ReturnUrl string  `json:"returnUrl"      dc:"买家付款成功跳转地址"`
}

func (in *OrderCreateInp) Filter(ctx context.Context) error {
	_, err := convert.YuanToFen(in.Money)
	return err
}

type OrderCreateModel struct {
	Order *payin.CreateOrderModel `json:"order"`
}

// OrderEditInp 修改/新增充值订单
type OrderEditInp struct {
	entity.AdminOrder
}

func (in *OrderEditInp) Filter(ctx context.Context) (err error) {
	if in.Id < 0 || in.Status < 0 {
		return gerror.New("订单 ID 或状态不合法")
	}
	if in.Id == 0 || in.Money != 0 {
		_, err = convert.YuanToFen(in.Money)
	}
	return err
}

type OrderEditModel struct{}

// OrderDeleteInp 删除充值订单
type OrderDeleteInp struct {
	Id interface{} `json:"id" v:"required#ID不能为空" dc:"ID"`
}

func (in *OrderDeleteInp) Filter(ctx context.Context) (err error) {
	return
}

type OrderDeleteModel struct{}

// OrderViewInp 获取指定充值订单信息
type OrderViewInp struct {
	Id int64 `json:"id" v:"required#ID不能为空" dc:"ID"`
}

func (in *OrderViewInp) Filter(ctx context.Context) (err error) {
	return
}

type OrderViewModel struct {
	entity.AdminOrder
}

// OrderListInp 获取充值订单列表
type OrderListInp struct {
	form.PageReq
	MemberId         uint64        `json:"memberId"          dc:"用户id"`
	OrderSn          string        `json:"orderSn"           dc:"业务订单号"`
	Status           int           `json:"status"            dc:"状态"`
	CreatedAt        []*gtime.Time `json:"createdAt"         dc:"创建时间"`
	PayLogOutTradeNo string        `json:"payLogOutTradeNo"  dc:"商户订单号"`
	ComplexMemberId  []string      `json:"complexMemberId" dc:"下单用户"`
}

func (in *OrderListInp) Filter(ctx context.Context) (err error) {
	return
}

type OrderListModel struct {
	entity.AdminOrder
	OutTradeNo       string            `json:"payLogOutTradeNo"  dc:"商户订单号"`
	PayType          string            `json:"payLogPayType"  dc:"支付类型"`
	PayStatus        int               `json:"payLogPayStatus" dc:"支付状态"`
	IsRefund         int               `json:"payLogIsRefund" dc:"支付退款状态"`
	ActualAmount     float64           `json:"payLogActualAmount" dc:"渠道实付金额"`
	ReconcilePending bool              `json:"reconcilePending" dc:"已支付但未入账，待核对补跑"`
	MemberBySumma    *hook.MemberSumma `json:"memberBySumma"   dc:"下单用户信息"`
}

// OrderExportModel 导出充值订单
type OrderExportModel struct {
	Id        int64       `json:"id"        dc:"主键"`
	MemberId  uint64      `json:"memberId"  dc:"用户id"`
	OrderType string      `json:"orderType" dc:"订单类型"`
	ProductId int64       `json:"productId" dc:"产品id"`
	OrderSn   string      `json:"orderSn"   dc:"关联订单号"`
	Money     float64     `json:"money"     dc:"充值金额"`
	Remark    string      `json:"remark"    dc:"备注"`
	Status    int         `json:"status"    dc:"状态"`
	CreatedAt *gtime.Time `json:"createdAt" dc:"创建时间"`
	UpdatedAt *gtime.Time `json:"updatedAt" dc:"修改时间"`
}

// OrderStatusInp 更新充值订单状态
type OrderStatusInp struct {
	Id     int64 `json:"id" v:"required#ID不能为空" dc:"ID"`
	Status int   `json:"status"                   dc:"状态"`
}

func (in *OrderStatusInp) Filter(ctx context.Context) error {
	if in.Id <= 0 || in.Status <= 0 || !dict.HasOptionKey(consts.OrderStatusOptions, in.Status) {
		return gerror.New("订单 ID 或状态不合法")
	}
	return nil
}

type OrderStatusModel struct{}

// OrderReconcileNotifyInp 管理端补跑已验签支付通知的业务入账。
// 仅用于“渠道已支付、本地业务回调失败”的待核对订单，不向渠道发起任何请求。
type OrderReconcileNotifyInp struct {
	Id int64 `json:"id" v:"required#ID不能为空" dc:"订单ID"`
}

func (in *OrderReconcileNotifyInp) Filter(ctx context.Context) error {
	if in.Id <= 0 {
		return gerror.New("订单 ID 不合法")
	}
	return nil
}

type OrderReconcileNotifyModel struct{}

// OrderReconcilePendingInp 查询待核对的已支付未入账订单。
type OrderReconcilePendingInp struct {
	Limit int `json:"limit" dc:"最大返回数量"`
}

func (in *OrderReconcilePendingInp) Filter(ctx context.Context) error {
	if in.Limit <= 0 || in.Limit > 500 {
		in.Limit = 100
	}
	return nil
}

// OrderReconcilePendingModel 已支付但业务待入账的充值订单摘要；不含用户敏感资料。
type OrderReconcilePendingModel struct {
	Id          int64   `json:"id" dc:"订单ID"`
	OrderSn     string  `json:"orderSn" dc:"业务订单号"`
	Money       float64 `json:"money" dc:"充值金额"`
	ActualAmount float64 `json:"actualAmount" dc:"渠道实付金额"`
	OutTradeNo  string  `json:"outTradeNo" dc:"商户订单号"`
	PayType     string  `json:"payType" dc:"支付方式"`
	CreatedAt   string  `json:"createdAt" dc:"创建时间"`
}
