// Package crons
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package crons

import (
	"context"
	"fmt"
	"strings"

	"hotgo/internal/library/cron"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/service"
)

func init() {
	cron.Register(PayReconcileAlert)
}

// PayReconcileAlert 已支付未入账充值订单的对账告警，只读扫描并输出可定位的告警日志。
var PayReconcileAlert = &cPayReconcileAlert{name: "pay_reconcile_alert"}

type cPayReconcileAlert struct {
	name string
}

func (c *cPayReconcileAlert) GetName() string {
	return c.name
}

// Execute 扫描“渠道已支付但业务仍待付款”的充值订单，记录告警供运维/管理员核对补跑。
// 只读，不修改订单或资金状态，不请求支付渠道。
func (c *cPayReconcileAlert) Execute(ctx context.Context, parser *cron.Parser) (err error) {
	list, err := service.AdminOrder().ReconcilePending(ctx, &adminin.OrderReconcilePendingInp{Limit: reconcileAlertLimit})
	if err != nil {
		parser.Logger.Warning(ctx, fmt.Sprintf("cron PayReconcileAlert 查询失败 err:%+v", err))
		return
	}
	if len(list) == 0 {
		return
	}
	parser.Logger.Warning(ctx, reconcileAlertMessage(list))
	return
}

// reconcileAlertLimit 单次告警最多列出的待核对订单数量，避免日志无限增长。
const reconcileAlertLimit = 50

// reconcileAlertMessage 生成脱敏的告警摘要：只包含订单号、金额与商户单号，不包含用户资料或渠道原文。
func reconcileAlertMessage(list []*adminin.OrderReconcilePendingModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "发现 %d 笔已支付未入账的充值订单，请到「充值订单」核对并补跑入账：", len(list))
	for i, item := range list {
		if i >= 10 {
			fmt.Fprintf(&b, " 等%d笔", len(list))
			break
		}
		if i > 0 {
			b.WriteString("；")
		}
		fmt.Fprintf(&b, "orderSn=%s money=%.2f actual=%.2f outTradeNo=%s",
			item.OrderSn, item.Money, item.ActualAmount, item.OutTradeNo)
	}
	return b.String()
}
