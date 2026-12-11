package payment

import (
	"testing"

	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/payment/alipay"
	"hotgo/internal/library/payment/qqpay"
	"hotgo/internal/library/payment/wxpay"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
)

func TestCheckNotify(t *testing.T) {
	oldConfig := GetConfig()
	defer SetConfig(oldConfig)

	config := &model.PayConfig{
		AliPayAppId: "ali-app",
		WxPayAppId:  "wx-app",
		WxPayMchId:  "wx-mch",
		QQPayAppId:  "qq-app",
		QQPayMchId:  "qq-mch",
	}
	SetConfig(config)

	tests := []struct {
		name      string
		client    PayClient
		payType   string
		data      *payin.NotifyModel
		pay       *entity.PayLog
		wantError bool
	}{
		{
			name:    "alipay matching bindings",
			client:  alipay.New(config),
			payType: consts.PayTypeAliPay,
			data: &payin.NotifyModel{
				OutTradeNo:    "out-1",
				TransactionId: "trade-1",
				PayAt:         gtime.Now(),
				AppId:         "ali-app",
				TotalAmount:   10,
				ActualAmount:  10,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-1",
				PayType:    consts.PayTypeAliPay,
				MchId:      "ali-app",
				PayAmount:  10,
			},
		},
		{
			name:    "wxpay discounted actual amount",
			client:  wxpay.New(config),
			payType: consts.PayTypeWxPay,
			data: &payin.NotifyModel{
				OutTradeNo:    "out-2",
				TransactionId: "trade-2",
				PayAt:         gtime.Now(),
				AppId:         "wx-app",
				MchId:         "wx-mch",
				TotalAmount:   100,
				ActualAmount:  80,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-2",
				PayType:    consts.PayTypeWxPay,
				MchId:      "wx-mch",
				PayAmount:  100,
			},
		},
		{
			name:    "qqpay matching bindings",
			client:  qqpay.New(config),
			payType: consts.PayTypeQQPay,
			data: &payin.NotifyModel{
				OutTradeNo:    "out-3",
				TransactionId: "trade-3",
				PayAt:         gtime.Now(),
				AppId:         "qq-app",
				MchId:         "qq-mch",
				TotalAmount:   20,
				ActualAmount:  20,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-3",
				PayType:    consts.PayTypeQQPay,
				MchId:      "qq-mch",
				PayAmount:  20,
			},
		},
		{
			name:      "missing notification",
			client:    alipay.New(config),
			payType:   consts.PayTypeAliPay,
			data:      nil,
			pay:       &entity.PayLog{},
			wantError: true,
		},
		{
			name:    "missing payment log",
			client:  alipay.New(config),
			payType: consts.PayTypeAliPay,
			data: &payin.NotifyModel{
				OutTradeNo: "out-1",
			},
			pay:       nil,
			wantError: true,
		},
		{
			name:    "mismatched out trade no",
			client:  alipay.New(config),
			payType: consts.PayTypeAliPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-other",
				TotalAmount:  10,
				ActualAmount: 10,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-1",
				PayType:    consts.PayTypeAliPay,
				MchId:      "ali-app",
				PayAmount:  10,
			},
			wantError: true,
		},
		{
			name:    "mismatched route pay type",
			client:  wxpay.New(config),
			payType: consts.PayTypeWxPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-1",
				TotalAmount:  10,
				ActualAmount: 10,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-1",
				PayType:    consts.PayTypeAliPay,
				MchId:      "ali-app",
				PayAmount:  10,
			},
			wantError: true,
		},
		{
			name:    "mismatched alipay app id",
			client:  alipay.New(config),
			payType: consts.PayTypeAliPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-1",
				AppId:        "other-app",
				TotalAmount:  10,
				ActualAmount: 10,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-1",
				PayType:    consts.PayTypeAliPay,
				MchId:      "ali-app",
				PayAmount:  10,
			},
			wantError: true,
		},
		{
			name:    "mismatched wxpay merchant id",
			client:  wxpay.New(config),
			payType: consts.PayTypeWxPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-2",
				AppId:        "wx-app",
				MchId:        "other-mch",
				TotalAmount:  10,
				ActualAmount: 10,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-2",
				PayType:    consts.PayTypeWxPay,
				MchId:      "wx-mch",
				PayAmount:  10,
			},
			wantError: true,
		},
		{
			name:    "mismatched qqpay merchant id",
			client:  qqpay.New(config),
			payType: consts.PayTypeQQPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-3",
				AppId:        "qq-app",
				MchId:        "other-mch",
				TotalAmount:  20,
				ActualAmount: 20,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-3",
				PayType:    consts.PayTypeQQPay,
				MchId:      "qq-mch",
				PayAmount:  20,
			},
			wantError: true,
		},
		{
			name:    "wrong provider total",
			client:  alipay.New(config),
			payType: consts.PayTypeAliPay,
			data: &payin.NotifyModel{
				OutTradeNo:   "out-1",
				AppId:        "ali-app",
				TotalAmount:  9,
				ActualAmount: 9,
			},
			pay: &entity.PayLog{
				OutTradeNo: "out-1",
				PayType:    consts.PayTypeAliPay,
				MchId:      "ali-app",
				PayAmount:  10,
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckNotify(tt.client, tt.payType, tt.data, tt.pay)
			if (err != nil) != tt.wantError {
				t.Fatalf("CheckNotify() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}
