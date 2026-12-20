// Package wxpay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package wxpay

import (
	"context"
	"crypto/rsa"
	"github.com/go-pay/crypto/xpem"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/go-pay/smap"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/payment/notify"
	"hotgo/internal/library/payment/payerr"
	weOpen "hotgo/internal/library/wechat"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
	"hotgo/utility/convert"
	"time"
)

func New(config *model.PayConfig) *wxPay {
	return &wxPay{
		config: config,
	}
}

type wxPay struct {
	config *model.PayConfig
}

// Refund 订单退款
func (h *wxPay) Refund(ctx context.Context, in payin.RefundInp) (res *payin.RefundModel, err error) {
	totalFen, err := convert.YuanToFen(in.Pay.PayAmount)
	if err != nil {
		return &payin.RefundModel{Rejected: true}, err
	}
	refundFen, err := convert.YuanToFen(in.RefundMoney)
	if err != nil {
		return &payin.RefundModel{Rejected: true}, err
	}
	client, err := GetClient(h.config)
	if err != nil {
		return &payin.RefundModel{Rejected: true}, gerror.Wrap(err, "微信退款客户端初始化失败，未提交退款请求")
	}

	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", in.Pay.OutTradeNo).
		Set("out_refund_no", in.RefundSn).
		Set("reason", in.Remark).
		SetBodyMap("amount", func(bm gopay.BodyMap) {
			bm.Set("total", totalFen).
				Set("currency", "CNY").
				Set("refund", refundFen)
		})

	refund, err := client.V3Refund(ctx, bm)
	if err != nil {
		return nil, gerror.Wrap(err, "微信退款请求结果未确认，请核对支付平台后处理")
	}
	if err = checkRefundResponse(refund); err != nil {
		return nil, err
	}
	return &payin.RefundModel{}, nil
}

// checkRefundResponse 将微信退款响应映射为明确的受理状态。
// PROCESSING 只表示已受理，不能当作最终退款完成。
func checkRefundResponse(refund *wechat.RefundRsp) error {
	if refund == nil {
		return gerror.New("微信退款响应为空，退款结果未确认，请核对支付平台后处理")
	}
	if refund.Error != "" || refund.Code != wechat.Success {
		return gerror.Newf("微信退款请求失败(code:%d error:%s)，退款结果未确认，请核对支付平台后处理",
			refund.Code, refund.Error)
	}
	if refund.ErrResponse.Code != "" {
		return gerror.Newf("微信返回业务错误(code:%s message:%s)，退款结果未确认，请核对支付平台后处理",
			refund.ErrResponse.Code, refund.ErrResponse.Message)
	}
	if refund.Response == nil {
		return gerror.New("微信退款响应明细为空，退款结果未确认，请核对支付平台后处理")
	}
	switch refund.Response.Status {
	case "SUCCESS":
		return nil
	case "PROCESSING":
		return gerror.New("微信已受理退款，尚未完成，请核对支付平台最终结果")
	default:
		return gerror.Newf("微信退款状态未确认(status:%s)，请核对支付平台后处理", refund.Response.Status)
	}
}

// Notify 异步通知
func (h *wxPay) Notify(ctx context.Context, in payin.NotifyInp) (res *payin.NotifyModel, err error) {
	notifyReq, err := wechat.V3ParseNotify(ghttp.RequestFromCtx(ctx).Request)
	if err != nil {
		return
	}

	client, err := GetClient(h.config)
	if err != nil {
		return
	}

	// 获取微信平台证书
	certMap, err := getPublicKeyMap(client)
	if err != nil {
		return
	}

	// 验证异步通知的签名
	if err = notifyReq.VerifySignByPKMap(certMap); err != nil {
		return
	}

	notify, err := notifyReq.DecryptPayCipherText(h.config.WxPayAPIv3Key)
	if err != nil {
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
	if notify.Appid == "" || notify.Mchid == "" {
		err = gerror.New("订单中没有找到应用ID或商户号！")
		return
	}
	if notify.Appid != h.config.WxPayAppId || notify.Mchid != h.config.WxPayMchId {
		err = gerror.New("微信应用ID或商户号与当前配置不一致！")
		return
	}
	if notify.Amount == nil {
		err = gerror.New("订单中没有找到支付金额！")
		return
	}
	res = new(payin.NotifyModel)
	res.TransactionId = notify.TransactionId
	res.OutTradeNo = notify.OutTradeNo
	res.PayAt = gtime.New(notify.SuccessTime)
	res.AppId = notify.Appid
	res.MchId = notify.Mchid
	res.TotalAmount = float64(notify.Amount.Total) / 100
	// amount.total 是订单总金额，amount.payer_total 是买家实际支付金额；
	// 使用优惠券时二者不同，金额校验分别使用这两个字段。
	res.ActualAmount = float64(notify.Amount.PayerTotal) / 100 // 转为元，和系统内保持一至
	res.RefundableAmount = res.ActualAmount                    // 微信退款上限亦以买家实付为准
	res.HasRefundableAmount = true
	return
}

// NotifyBindings 校验三方通知验签后的绑定信息与支付记录是否一致
func (h *wxPay) NotifyBindings(data *payin.NotifyModel, pay *entity.PayLog) error {
	if data == nil || pay == nil {
		return gerror.New("支付通知参数不完整")
	}
	if data.AppId == "" || data.MchId == "" ||
		data.AppId != h.config.WxPayAppId || data.MchId != h.config.WxPayMchId {
		return gerror.New("支付通知应用ID或商户号与当前配置不一致，拒绝处理")
	}
	if pay.PayType != consts.PayTypeWxPay || pay.MchId != h.config.WxPayMchId {
		return gerror.New("支付记录与当前微信支付配置不一致，拒绝处理")
	}
	return notify.CheckAmount(data.TotalAmount, data.ActualAmount, pay.PayAmount)
}

// CreateOrder 创建订单。金额换算、交易方式校验、客户端配置与平台证书/JS-SDK 准备属于
// 确定未向微信支付提交下单请求的失败；统一下单请求发出后的错误结果未知，不标记为本地失败。
func (h *wxPay) CreateOrder(ctx context.Context, in payin.CreateOrderInp) (res *payin.CreateOrderModel, err error) {
	totalFen, err := convert.YuanToFen(in.Pay.PayAmount)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}
	switch in.Pay.TradeType {
	case consts.TradeTypeWxScan:
		return h.scan(ctx, in, totalFen)
	case consts.TradeTypeWxMP, consts.TradeTypeWxMini:
		return h.jsapi(ctx, in, totalFen)
	case consts.TradeTypeWxH5:
		return h.h5(ctx, in, totalFen)
	default:
		err = payerr.NewUnsupported(gerror.Newf("暂未支持的交易方式：%v", in.Pay.TradeType).Error())
	}
	return
}

func GetClient(config *model.PayConfig) (client *wechat.ClientV3, err error) {
	client, err = wechat.NewClientV3(config.WxPayMchId, config.WxPaySerialNo, config.WxPayAPIv3Key, config.WxPayPrivateKey)
	if err != nil {
		// 本地私钥/商户配置解析失败，此时尚未向微信网络发起任何请求。
		return nil, payerr.WrapLocal(err)
	}

	if _, _, err = client.GetAndSelectNewestCertALL(); err != nil {
		return nil, err
	}

	serialNo, snCertMap, err := client.GetAndSelectNewestCert()
	if err != nil {
		return
	}

	client.SnCertMap = smap.Map[string, *rsa.PublicKey]{}
	for sn, cert := range snCertMap {
		pubKey, err := xpem.DecodePublicKey([]byte(cert))
		if err != nil {
			return nil, err
		}
		client.SnCertMap.Store(sn, pubKey)
	}

	client.WxSerialNo = serialNo

	// 打开Debug开关，输出日志，默认关闭
	if config.Debug {
		client.DebugSwitch = gopay.DebugOn
	}
	return
}

func getPublicKeyMap(client *wechat.ClientV3) (wxPublicKeyMap map[string]*rsa.PublicKey, err error) {
	serialNo, snCertMap, err := client.GetAndSelectNewestCert()
	if err != nil {
		return
	}

	client.SnCertMap = smap.Map[string, *rsa.PublicKey]{}
	for sn, cert := range snCertMap {
		pubKey, err := xpem.DecodePublicKey([]byte(cert))
		if err != nil {
			return nil, err
		}
		client.SnCertMap.Store(sn, pubKey)
	}
	client.WxSerialNo = serialNo

	wxPublicKeyMap = client.WxPublicKeyMap()
	return
}

// scan 创建扫码支付订单
func (h *wxPay) scan(ctx context.Context, in payin.CreateOrderInp, totalFen int64) (res *payin.CreateOrderModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		// 客户端配置与平台证书准备失败时尚未调用统一下单接口，属于确定未向渠道下单。
		return nil, payerr.WrapLocal(err)
	}

	bm := make(gopay.BodyMap)
	bm.Set("appid", h.config.WxPayAppId).
		Set("mchid", h.config.WxPayMchId).
		Set("description", in.Pay.Subject).
		Set("out_trade_no", in.Pay.OutTradeNo).
		Set("time_expire", time.Now().Add(2*time.Hour).Format(time.RFC3339)).
		Set("notify_url", in.Pay.NotifyUrl).
		SetBodyMap("amount", func(bm gopay.BodyMap) {
			bm.Set("total", totalFen).
				Set("currency", "CNY")
		})

	wxRsp, err := client.V3TransactionNative(ctx, bm)
	if err != nil {
		return
	}

	if wxRsp.Code != 0 {
		err = gerror.New(wxRsp.Error)
		return
	}

	res = new(payin.CreateOrderModel)
	res.TradeType = in.Pay.TradeType
	res.PayURL = wxRsp.Response.CodeUrl
	res.OutTradeNo = in.Pay.OutTradeNo
	return
}

// h5 创建H5支付订单
func (h *wxPay) h5(ctx context.Context, in payin.CreateOrderInp, totalFen int64) (res *payin.CreateOrderModel, err error) {
	client, err := GetClient(h.config)
	if err != nil {
		// 客户端配置与平台证书准备失败时尚未调用统一下单接口，属于确定未向渠道下单。
		return nil, payerr.WrapLocal(err)
	}

	// 初始化参数Map
	bm := make(gopay.BodyMap)
	bm.Set("appid", h.config.WxPayAppId).
		Set("mchid", h.config.WxPayMchId).
		Set("description", in.Pay.Subject).
		Set("out_trade_no", in.Pay.OutTradeNo).
		Set("time_expire", time.Now().Add(2*time.Hour).Format(time.RFC3339)).
		Set("notify_url", in.Pay.NotifyUrl).
		SetBodyMap("amount", func(b gopay.BodyMap) {
			b.Set("total", totalFen).
				Set("currency", "CNY")
		}).
		SetBodyMap("scene_info", func(b gopay.BodyMap) {
			b.Set("payer_client_ip", in.Pay.CreateIp).
				SetBodyMap("h5_info", func(b gopay.BodyMap) {
					b.Set("type", "Wap")
				})
		})

	// 请求支付下单，成功后得到结果
	wxRsp, err := client.V3TransactionH5(ctx, bm)
	if err != nil {
		return
	}

	if wxRsp.Code != 0 {
		err = gerror.New(wxRsp.Error)
		return
	}

	res = new(payin.CreateOrderModel)
	res.TradeType = in.Pay.TradeType
	res.PayURL = wxRsp.Response.H5Url
	res.OutTradeNo = in.Pay.OutTradeNo
	return
}

// jsapi 创建jsapi支付订单
func (h *wxPay) jsapi(ctx context.Context, in payin.CreateOrderInp, totalFen int64) (res *payin.CreateOrderModel, err error) {
	jsApi := new(payin.JSAPI)
	jsApi.Config, err = weOpen.GetJsConfig(ctx, in.Pay.ReturnUrl)
	if err != nil {
		// 公众号 JS-SDK 配置获取失败发生在统一下单之前，尚未向微信支付提交订单。
		return nil, payerr.WrapLocal(err)
	}

	client, err := GetClient(h.config)
	if err != nil {
		return nil, payerr.WrapLocal(err)
	}

	bm := make(gopay.BodyMap)
	bm.Set("appid", h.config.WxPayAppId).
		Set("mchid", h.config.WxPayMchId).
		Set("description", in.Pay.Subject).
		Set("out_trade_no", in.Pay.OutTradeNo).
		Set("time_expire", time.Now().Add(2*time.Hour).Format(time.RFC3339)).
		Set("notify_url", in.Pay.NotifyUrl).
		SetBodyMap("amount", func(bm gopay.BodyMap) {
			bm.Set("total", totalFen).
				Set("currency", "CNY")
		}).
		SetBodyMap("payer", func(bm gopay.BodyMap) {
			bm.Set("openid", in.Pay.Openid)
		})

	wxRsp, err := client.V3TransactionJsapi(ctx, bm)
	if err != nil {
		return
	}

	if wxRsp.Code != 0 {
		err = gerror.New(wxRsp.Error)
		return
	}

	js, err := client.PaySignOfJSAPI(h.config.WxPayAppId, wxRsp.Response.PrepayId)
	if err != nil {
		return
	}
	jsApi.Params = js

	res = new(payin.CreateOrderModel)
	res.TradeType = in.Pay.TradeType
	res.OutTradeNo = in.Pay.OutTradeNo
	res.JsApi = jsApi
	return
}
