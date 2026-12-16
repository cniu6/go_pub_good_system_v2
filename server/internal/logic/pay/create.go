// Package pay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package pay

// 订单创建

import (
	"context"
	"fmt"
	v1 "hotgo/api/api/pay/v1"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/location"
	"hotgo/internal/library/payment"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"
	"hotgo/utility/validate"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/encoding/gjson"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/util/gmeta"
)

// recordPayment 在向渠道下单前冻结充值订单的金额和收款人，网络请求不占用数据库事务。
// 使用 InsertAndGetId 回填真实主键，供“未发出渠道请求”的确定性失败按单号+状态清理。
func (s *sPay) recordPayment(ctx context.Context, data *entity.PayLog) error {
	insert := func(ctx context.Context) error {
		id, err := dao.PayLog.Ctx(ctx).Data(data).OmitEmptyData().InsertAndGetId()
		if err != nil {
			return err
		}
		data.Id = id
		return nil
	}
	if data.OrderGroup != consts.OrderGroupAdminOrder {
		return insert(ctx)
	}
	return dao.PayLog.Transaction(ctx, func(ctx context.Context, _ gdb.TX) error {
		var order *entity.AdminOrder
		if err := dao.AdminOrder.Ctx(ctx).Where(dao.AdminOrder.Columns().OrderSn, data.OrderSn).LockUpdate().Scan(&order); err != nil {
			return err
		}
		if order == nil || order.Status != consts.OrderStatusNotPay || order.MemberId != data.MemberId || order.Money != data.PayAmount {
			return gerror.New("充值订单已变更，请刷新后重新付款")
		}
		count, err := dao.PayLog.Ctx(ctx).Where(dao.PayLog.Columns().OrderSn, data.OrderSn).Count()
		if err != nil {
			return err
		}
		if count > 0 {
			return gerror.New("充值订单已关联支付记录，请勿重复下单")
		}
		return insert(ctx)
	})
}

// clearUnsentPayment 仅在明确未向渠道发出请求时清理本地占位；返回是否确实清理成功。
func (s *sPay) clearUnsentPayment(ctx context.Context, pay *entity.PayLog) error {
	if pay == nil || pay.Id <= 0 || pay.OutTradeNo == "" {
		return nil
	}
	cols := dao.PayLog.Columns()
	result, err := dao.PayLog.Ctx(ctx).WherePri(pay.Id).
		Where(cols.OutTradeNo, pay.OutTradeNo).
		Where(cols.OrderSn, pay.OrderSn).
		Where(cols.PayStatus, consts.PayStatusWait).
		Where(cols.IsRefund, consts.RefundStatusNo).
		Where(cols.TransactionId, "").
		Delete()
	if err != nil {
		return gerror.Wrap(err, "清理本地支付单失败")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return gerror.Wrap(err, "确认本地支付单清理结果失败")
	}
	if affected != 1 {
		return gerror.New("支付单状态已变化，不能自动清理，请人工核对")
	}
	return nil
}

// Create 创建支付订单和日志
func (s *sPay) Create(ctx context.Context, in payin.PayCreateInp) (res *payin.PayCreateModel, err error) {
	if err = validate.PreFilter(ctx, &in); err != nil {
		return
	}
	// 支付方式与交易方式的确定性校验前移到任何本地落库之前，
	// 避免不支持的请求冻结订单或留下需要清理的支付单。
	if !validate.InSlice(consts.PayTypeSlice, in.PayType) {
		return nil, gerror.Newf("暂不支持的支付方式:%v", in.PayType)
	}
	if in.TradeType != "" && !payment.IsSupportedTradeType(in.PayType, in.TradeType) {
		return nil, gerror.Newf("暂未支持的交易方式:%v", in.TradeType)
	}
	request := ghttp.RequestFromCtx(ctx)
	if in.TradeType == "" {
		in.TradeType = payment.AutoTradeType(in.PayType, request.UserAgent())
	}

	if in.Openid == "" {
		if in.Openid, err = service.CommonWechat().GetOpenId(ctx); err != nil {
			return
		}
	}

	if in.TradeType == consts.TradeTypeWxMP {
		if in.Openid == "" {
			err = gerror.New("微信公众号支付必须设置openid")
			return
		}
		if in.ReturnUrl == "" {
			err = gerror.New("微信公众号支付必须设置同步通知地址")
			return
		}
	}

	notifyURL, err := s.GenNotifyURL(ctx, in)
	if err != nil {
		return
	}

	config := payment.GetConfig()
	mchId := ""
	switch in.PayType {
	case consts.PayTypeAliPay:
		mchId = config.AliPayAppId
	case consts.PayTypeWxPay:
		mchId = config.WxPayMchId
	case consts.PayTypeQQPay:
		mchId = config.QQPayMchId
	}

	data := &entity.PayLog{
		MemberId:      contexts.GetUserId(ctx),
		AppId:         contexts.GetModule(ctx),
		AddonsName:    contexts.GetAddonName(ctx),
		OrderSn:       in.OrderSn,
		OrderGroup:    in.OrderGroup,
		Openid:        in.Openid,
		MchId:         mchId,
		Subject:       in.Subject,
		Detail:        in.Detail,
		OutTradeNo:    payment.GenOutTradeNo(ctx),
		TransactionId: "",
		PayType:       in.PayType,
		PayAmount:     in.PayAmount,
		PayStatus:     consts.PayStatusWait,
		TradeType:     in.TradeType,
		IsRefund:      consts.RefundStatusNo,
		CreateIp:      location.GetClientIp(request),
		NotifyUrl:     notifyURL,
		ReturnUrl:     in.ReturnUrl,
		TraceIds:      gjson.New([]string{gctx.CtxId(ctx)}),
		Status:        consts.StatusEnabled,
	}

	if err = s.recordPayment(ctx, data); err != nil {
		return
	}

	// 创建第三方平台支付订单。只有渠道实现显式返回 LocalCreateFailure 才清理占位；
	// 网络结果未知时保留商户单号，供迟到通知和对账使用。
	order, err := payment.New(in.PayType).CreateOrder(ctx, payin.CreateOrderInp{Pay: data})
	if err != nil {
		if payment.IsLocalCreateFailure(err) {
			if cleanErr := s.clearUnsentPayment(ctx, data); cleanErr != nil {
				return nil, cleanErr
			}
			return nil, gerror.Wrap(err, "创建支付单失败，请修改后重试")
		}
		return nil, gerror.Wrapf(err, "支付单[%s]未确认，请查询订单或核对渠道后再操作", data.OutTradeNo)
	}

	res = new(payin.PayCreateModel)
	res.Order = order
	return
}

// GenNotifyURL 生成支付通知地址
func (s *sPay) GenNotifyURL(ctx context.Context, in payin.PayCreateInp) (notifyURL string, err error) {
	basic, err := service.SysConfig().GetBasic(ctx)
	if err != nil {
		return
	}

	if basic.Domain == "" {
		err = gerror.New("请先到后台【系统设置】-【配置管理】中设置网站域名！")
		return
	}

	if !validate.IsURL(basic.Domain) {
		err = gerror.New("网站域名格式有误，请检查！")
		return
	}

	var object interface{}
	switch in.PayType {
	case consts.PayTypeAliPay:
		object = v1.NotifyAliPayReq{}
	case consts.PayTypeWxPay:
		object = v1.NotifyWxPayReq{}
	case consts.PayTypeQQPay:
		object = v1.NotifyQQPayReq{}
	default:
		err = gerror.Newf("未被支持的支付方式：%v", in.PayType)
		return
	}

	notifyURL = fmt.Sprintf("%s%s%s",
		basic.Domain,
		g.Cfg().MustGet(ctx, "router.api.prefix", "/api").String(),
		gmeta.Get(object, "path").String(),
	)
	return
}
