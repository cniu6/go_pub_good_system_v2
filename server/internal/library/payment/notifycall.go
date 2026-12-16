// Package payment
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package payment

import (
	"context"
	"sync"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/internal/library/contexts"
	"hotgo/internal/model/input/payin"
)

// 异步回调

type NotifyCallFunc func(ctx context.Context, pay *payin.NotifyCallFuncInp) (err error)

var (
	notifyCall = make(map[string]NotifyCallFunc)
	ncLock     sync.Mutex
)

// RegisterNotifyCall 注册支付成功回调方法
func RegisterNotifyCall(group string, f NotifyCallFunc) {
	ncLock.Lock()
	defer ncLock.Unlock()
	if _, ok := notifyCall[group]; ok {
		panic("notifyCall repeat registration, group:" + group)
	}
	notifyCall[group] = f
}

// RegisterNotifyCallMap 注册支付成功回调方法
func RegisterNotifyCallMap(calls map[string]NotifyCallFunc) {
	for group, f := range calls {
		RegisterNotifyCall(group, f)
	}
}

// NotifyCall 执行订单分组的业务回调
// 同步执行并返回错误，调用方可根据错误决定是否允许支付平台重试；回调 panic 被恢复为业务错误，避免带崩 HTTP 协程且保留重试语义。
func NotifyCall(ctx context.Context, in *payin.NotifyCallFuncInp) (err error) {
	if in == nil || in.Pay == nil {
		return gerror.New("支付回调参数不能为空")
	}
	ncLock.Lock()
	f, ok := notifyCall[in.Pay.OrderGroup]
	ncLock.Unlock()
	if !ok {
		return
	}
	ctx = contexts.Detach(ctx)
	defer func() {
		if r := recover(); r != nil {
			// 栈帧可能包含请求参数或敏感数据，日志只保留分组与订单号用于定位。
			g.Log().Errorf(ctx, "payment.NotifyCall panic orderGroup:%v orderSn:%v",
				in.Pay.OrderGroup, in.Pay.OrderSn)
			err = gerror.New("支付业务回调异常，请核对订单后重试")
		}
	}()
	if err = f(ctx, in); err != nil {
		// 只记录定位和错误摘要，禁止写入通知原文、金额或用户资料等敏感字段。
		g.Log().Warningf(ctx, "payment.NotifyCall failed orderGroup:%v orderSn:%v err:%v",
			in.Pay.OrderGroup, in.Pay.OrderSn, err)
	}
	return
}
