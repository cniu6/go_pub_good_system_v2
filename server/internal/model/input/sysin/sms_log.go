// Package sysin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sysin

import (
	"context"
	"hotgo/internal/consts"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/form"
	"hotgo/utility/validate"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"
)

// SmsLogEditInp 修改/新增数据
type SmsLogEditInp struct {
	entity.SysSmsLog
}

type SmsLogEditModel struct{}

// SmsLogDeleteInp 删除
type SmsLogDeleteInp struct {
	Id interface{} `json:"id" v:"required#短信记录ID不能为空" dc:"短信记录ID"`
}

type SmsLogDeleteModel struct{}

// SmsLogViewInp 获取信息
type SmsLogViewInp struct {
	Id int64 `json:"id" v:"required#短信记录ID不能为空" dc:"短信记录ID"`
}

type SmsLogViewModel struct {
	entity.SysSmsLog
}

// SmsLogListInp 获取列表
type SmsLogListInp struct {
	form.PageReq
	form.StatusReq
	Mobile    string        `json:"mobile"    dc:"手机号"`
	Ip        string        `json:"ip"        dc:"IP"`
	Event     string        `json:"event"     dc:"事件"`
	CreatedAt []*gtime.Time `json:"createdAt" dc:"创建时间"`
}

func (in *SmsLogListInp) Filter(ctx context.Context) (err error) {
	if in.Event != "" {
		if _, ok := consts.SmsTemplateEventMap[in.Event]; !ok {
			err = gerror.Newf("无效的事件类型:%v", in.Event)
			return
		}
	}
	return
}

type SmsLogListModel struct {
	entity.SysSmsLog
}

// SmsLogStatusInp 更新状态
type SmsLogStatusInp struct {
	entity.SysSmsLog
}

type SmsLogStatusModel struct{}

// 验证码用途只能在服务端确定，客户端不能通过请求字段切换。
const (
	CodeScopeBusiness = "business"
	CodeScopeBind     = "bind"
	CodeScopeTest     = "test"
)

// SendCodeInp 发送验证码
type SendCodeInp struct {
	Event    string `json:"event"     description:"事件"`  // 必填
	Mobile   string `json:"mobile"    description:"手机号"` // 必填
	Code     string `json:"-"         description:"验证码或短信内容"`
	Template string `json:"-"         description:"发信模板 "`
	// Scope 标记验证码用途；由 service 层按调用入口固定，客户端不能通过 JSON 传入。
	Scope string `json:"-" description:"验证码用途"`
	// Target 仅在绑定验证码中使用，绑定目标由登录用户指定的新手机号决定。
	Target string `json:"-" description:"绑定目标"`
	// OperatorId 仅在绑定验证码中使用，核对人固定为发送时的登录用户。
	OperatorId int64 `json:"-" description:"绑定操作人"`
}

// SendBindSmsInp 发送换绑/首次绑定手机号验证码
type SendBindSmsInp struct {
	Mobile string `json:"mobile" v:"required#换绑手机号不能为空" description:"新手机号"`
}

func (in *SendBindSmsInp) Filter(ctx context.Context) (err error) {
	in.Mobile = strings.TrimSpace(in.Mobile)
	if in.Mobile == "" {
		return gerror.New("换绑手机号不能为空")
	}
	if !validate.IsChineseMobile(in.Mobile) {
		return gerror.New("手机号码不正确")
	}
	return nil
}

// VerifyCodeInp 效验验证码
type VerifyCodeInp struct {
	Event  string `json:"event"     description:"事件"`       // 必填
	Mobile string `json:"mobile"    description:"手机号"`      // 必填
	Code   string `json:"code"      description:"验证码或短信内容"` // 必填
}
