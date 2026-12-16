// Package common
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package common

import (
	"context"
	"github.com/gogf/gf/v2/errors/gerror"
	"hotgo/api/admin/common"
	"hotgo/internal/consts"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
)

var Sms = new(cSms)

type cSms struct{}

// SendTest 发送测试短信；测试码与业务/绑定验证码完全隔离。
func (c *cSms) SendTest(ctx context.Context, req *common.SendTestSmsReq) (res *common.SendTestSmsRes, err error) {
	in := req.SendCodeInp
	in.Event = consts.SmsTemplateCode
	in.Scope = sysin.CodeScopeTest
	err = service.SysSmsLog().SendCode(ctx, &in)
	return
}

// SendBindSms 发送换绑短信
func (c *cSms) SendBindSms(ctx context.Context, req *common.SendBindSmsReq) (res *common.SendBindSmsRes, err error) {
	err = service.SysSmsLog().SendBindCode(ctx, &req.SendBindSmsInp)
	return
}

// SendSms 发送短信，公开入口只允许登录和注册事件。
func (c *cSms) SendSms(ctx context.Context, req *common.SendSmsReq) (res *common.SendSmsRes, err error) {
	if req.Event != consts.SmsTemplateLogin && req.Event != consts.SmsTemplateRegister {
		err = gerror.New("该短信类型不能通过公开接口发送")
		return
	}
	in := req.SendCodeInp
	in.Scope = sysin.CodeScopeBusiness
	err = service.SysSmsLog().SendCode(ctx, &in)
	return
}
