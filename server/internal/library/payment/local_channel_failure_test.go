package payment_test

import (
	"context"
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/library/payment"
	"hotgo/internal/library/payment/alipay"
	"hotgo/internal/library/payment/qqpay"
	"hotgo/internal/library/payment/wxpay"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
)

func TestChannelsReturnLocalFailureBeforeChannelRequest(t *testing.T) {
	ctx := context.Background()

	// 支付宝：缺失本地证书配置时客户端初始化失败，尚未发出下单请求。
	aliIn := payin.CreateOrderInp{Pay: &entity.PayLog{
		PayType: consts.PayTypeAliPay, TradeType: consts.TradeTypeAliScan, PayAmount: 1,
	}}
	if _, err := alipay.New(&model.PayConfig{}).CreateOrder(ctx, aliIn); !payment.IsLocalCreateFailure(err) {
		t.Fatalf("alipay local config failure = %v, want local failure", err)
	}

	// 微信与 QQ：金额换算失败在本地即可确定，不应误报为渠道结果未确认。
	for _, tc := range []struct {
		name   string
		client payment.PayClient
	}{
		{name: "wxpay", client: wxpay.New(&model.PayConfig{})},
		{name: "qqpay", client: qqpay.New(&model.PayConfig{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.client.CreateOrder(ctx, payin.CreateOrderInp{Pay: &entity.PayLog{
				TradeType: consts.TradeTypeWxScan, PayAmount: 0,
			}})
			if !payment.IsLocalCreateFailure(err) {
				t.Fatalf("invalid amount = %v, want local failure", err)
			}
		})
	}

	// 交易方式不支持属于本地确定性失败（微信在金额换算后检查）。
	if _, err := wxpay.New(&model.PayConfig{}).CreateOrder(ctx, payin.CreateOrderInp{Pay: &entity.PayLog{
		TradeType: "unsupported", PayAmount: 1,
	}}); !payment.IsLocalCreateFailure(err) {
		t.Fatalf("unsupported trade type = %v, want local failure", err)
	}
}

func TestRefundableFundsFallsBackOnlyForLegacyRows(t *testing.T) {
	refund := 80.0
	if got := payment.RefundableFunds(&entity.PayLog{ActualAmount: 100, RefundableAmount: &refund}); got != 80 {
		t.Fatalf("explicit refundable amount = %v, want 80", got)
	}
	zero := 0.0
	if got := payment.RefundableFunds(&entity.PayLog{ActualAmount: 100, RefundableAmount: &zero}); got != 0 {
		t.Fatalf("explicit zero refundable amount = %v, want 0", got)
	}
	if got := payment.RefundableFunds(&entity.PayLog{ActualAmount: 80}); got != 80 {
		t.Fatalf("legacy fallback = %v, want 80", got)
	}
}
