// Package sysin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sysin

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/form"
	"hotgo/utility/validate"
)

// EmsLogEditInp 修改/新增数据
type EmsLogEditInp struct {
	entity.SysEmsLog
}

type EmsLogEditModel struct{}

// EmsLogDeleteInp 删除
type EmsLogDeleteInp struct {
	Id interface{} `json:"id" v:"required#邮件记录ID不能为空" dc:"邮件记录ID"`
}

type EmsLogDeleteModel struct{}

// EmsLogViewInp 获取信息
type EmsLogViewInp struct {
	Id int64 `json:"id" v:"required#邮件记录ID不能为空" dc:"邮件记录ID"`
}

type EmsLogViewModel struct {
	entity.SysEmsLog
}

// EmsLogListInp 获取列表
type EmsLogListInp struct {
	form.PageReq

	form.StatusReq
	Title   string `json:"title"`
	Content string `json:"content"`
}

type EmsLogListModel struct {
	entity.SysEmsLog
}

// EmsLogStatusInp 更新状态
type EmsLogStatusInp struct {
	entity.SysSmsLog
}

type EmsLogStatusModel struct{}

// SendEmsInp 发送邮件
type SendEmsInp struct {
	Event    string `json:"event"   v:"required#邮件事件不能为空"    description:"事件"`
	Email    string `json:"email"   v:"required#邮箱地址不能为空"   description:"邮箱地址"`
	Code     string `json:"code"      description:"验证码或短信内容"`
	Content  string `json:"content"      description:"邮件内容"`
	Template string `json:"-"         description:"发信模板"`
	TplData  g.Map  `json:"-" description:"模板变量"`
	// Scope 标记验证码用途；由 service 层按调用入口固定，客户端不能通过 JSON 传入。
	Scope string `json:"-" description:"验证码用途"`
	// Target 仅在绑定验证码中使用，绑定目标由登录用户指定的新邮箱决定。
	Target string `json:"-" description:"绑定目标"`
	// OperatorId 仅在绑定验证码中使用，核对人固定为发送时的登录用户。
	OperatorId int64 `json:"-" description:"绑定操作人"`
}

// SendBindEmsInp 发送换绑/首次绑定邮箱验证码
type SendBindEmsInp struct {
	Email string `json:"email" v:"required#换绑邮箱不能为空" description:"新邮箱"`
}

func (in *SendBindEmsInp) Filter(ctx context.Context) (err error) {
	in.Email = strings.TrimSpace(in.Email)
	if in.Email == "" {
		return gerror.New("换绑邮箱不能为空")
	}
	if !validate.IsEmail(in.Email) {
		return gerror.New("邮箱格式不正确")
	}
	return nil
}

// VerifyEmsCodeInp 效验验证码
type VerifyEmsCodeInp struct {
	Event string `json:"event"   v:"required#邮件事件不能为空"    description:"事件"`
	Email string `json:"email"   v:"required#邮箱地址不能为空"   description:"邮箱地址"`
	Code  string `json:"code"      description:"验证码"`
}
