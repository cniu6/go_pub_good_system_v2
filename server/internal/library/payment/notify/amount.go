// Package notify
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package notify

import (
	"math"

	"hotgo/internal/model/entity"

	"github.com/gogf/gf/v2/errors/gerror"
)

// amountTolerance 三方金额单位与系统金额单位的换算容差（元）
const amountTolerance = 0.005

// ActualCovers 判断渠道实际资金金额是否覆盖业务要求的金额（元）。
// 充值入账必须以本函数判定；优惠导致的实付低于订单总额时不得入账。
func ActualCovers(actual, required float64) bool {
	if math.IsNaN(actual) || math.IsInf(actual, 0) || math.IsNaN(required) || math.IsInf(required, 0) {
		return false
	}
	return actual > 0 && actual >= required-amountTolerance
}

// CheckAmount 校验三方通知中的订单总金额和实付金额。
// 订单总金额用于匹配支付记录中的下单金额；实付金额允许因三方优惠而小于总金额。
func CheckAmount(totalAmount, actualAmount, payAmount float64) error {
	if math.IsNaN(totalAmount) || math.IsInf(totalAmount, 0) || totalAmount <= 0 {
		return gerror.New("支付通知中的订单总金额不合法")
	}
	if math.IsNaN(actualAmount) || math.IsInf(actualAmount, 0) || actualAmount < 0 {
		return gerror.New("支付通知中的实付金额不合法")
	}
	if actualAmount > totalAmount+amountTolerance {
		return gerror.New("支付通知中的实付金额大于订单总金额")
	}
	if math.IsNaN(payAmount) || math.IsInf(payAmount, 0) || payAmount <= 0 {
		return gerror.New("支付记录中的支付金额不合法")
	}
	diff := payAmount - totalAmount
	if diff < -amountTolerance || diff > amountTolerance {
		return gerror.Newf("支付通知订单总金额[%v]与支付记录金额[%v]不一致，拒绝处理", totalAmount, payAmount)
	}
	return nil
}

// CheckBindings 校验三方回调路径绑定的支付方式与支付记录是否一致
func CheckBindings(payType string, pay *entity.PayLog) error {
	if pay == nil {
		return gerror.New("支付记录不存在")
	}
	if pay.PayType != payType {
		return gerror.Newf("回调支付方式[%v]与支付记录[%v]不一致，拒绝处理", payType, pay.PayType)
	}
	return nil
}
