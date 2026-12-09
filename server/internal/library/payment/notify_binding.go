// Package payment
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package payment

import (
	"hotgo/internal/library/payment/notify"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"

	"github.com/gogf/gf/v2/errors/gerror"
)

// CheckNotify 校验三方通知、回调路径与支付记录是否指向同一笔支付
func CheckNotify(client PayClient, payType string, data *payin.NotifyModel, pay *entity.PayLog) error {
	if data == nil {
		return gerror.New("支付通知参数不完整")
	}
	if data.OutTradeNo == "" || pay == nil || pay.OutTradeNo != data.OutTradeNo {
		return gerror.New("支付通知商户单号与支付记录不一致，拒绝处理")
	}
	if err := notify.CheckBindings(payType, pay); err != nil {
		return err
	}
	return client.NotifyBindings(data, pay)
}
