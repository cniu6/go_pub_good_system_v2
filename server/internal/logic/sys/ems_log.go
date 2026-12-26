// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"fmt"
	"strings"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/ems"
	"hotgo/internal/library/location"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
	"hotgo/utility/charset"
	"hotgo/utility/simple"
	"hotgo/utility/useragent"
	"hotgo/utility/validate"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/os/gview"
	"github.com/gogf/gf/v2/text/gstr"
	"github.com/gogf/gf/v2/util/grand"
)

type sSysEmsLog struct{}

func NewSysEmsLog() *sSysEmsLog {
	return &sSysEmsLog{}
}

func init() {
	service.RegisterSysEmsLog(NewSysEmsLog())
}

// Delete 删除
func (s *sSysEmsLog) Delete(ctx context.Context, in *sysin.EmsLogDeleteInp) (err error) {
	_, err = dao.SysEmsLog.Ctx(ctx).Where("id", in.Id).Delete()
	return
}

// Edit 修改/新增
func (s *sSysEmsLog) Edit(ctx context.Context, in *sysin.EmsLogEditInp) (err error) {
	if in.Ip == "" {
		err = gerror.New("ip不能为空")
		return
	}

	// 修改
	if in.Id > 0 {
		_, err = dao.SysEmsLog.Ctx(ctx).Where("id", in.Id).Data(in).Update()
		return
	}

	// 新增
	_, err = dao.SysEmsLog.Ctx(ctx).Data(in).OmitEmptyData().Insert()
	return
}

// Status 更新部门状态
func (s *sSysEmsLog) Status(ctx context.Context, in *sysin.EmsLogStatusInp) (err error) {
	if in.Id <= 0 {
		err = gerror.New("ID不能为空")
		return
	}

	if in.Status <= 0 {
		err = gerror.New("状态不能为空")
		return
	}

	if !validate.InSlice(consts.StatusSlice, in.Status) {
		err = gerror.New("状态不正确")
		return
	}

	// 修改
	_, err = dao.SysEmsLog.Ctx(ctx).Where("id", in.Id).Data("status", in.Status).Update()
	return
}

// View 获取指定字典类型信息
func (s *sSysEmsLog) View(ctx context.Context, in *sysin.EmsLogViewInp) (res *sysin.EmsLogViewModel, err error) {
	err = dao.SysEmsLog.Ctx(ctx).Where("id", in.Id).Scan(&res)
	return
}

// List 获取列表
func (s *sSysEmsLog) List(ctx context.Context, in *sysin.EmsLogListInp) (list []*sysin.EmsLogListModel, totalCount int, err error) {
	mod := dao.SysEmsLog.Ctx(ctx)

	if in.Status > 0 {
		mod = mod.Where("status", in.Status)
	}

	totalCount, err = mod.Count()
	if err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}

	if totalCount == 0 {
		return
	}

	err = mod.Page(in.Page, in.PerPage).Order("id desc").Scan(&list)
	return
}

// SendBindCode 向用户指定的新邮箱发送绑定验证码，首次绑定和换绑共用目标值。
func (s *sSysEmsLog) SendBindCode(ctx context.Context, in *sysin.SendBindEmsInp) (err error) {
	if in == nil {
		return gerror.New("换绑邮箱不能为空")
	}
	if err = in.Filter(ctx); err != nil {
		return
	}
	memberId := contexts.GetUserId(ctx)
	if memberId <= 0 {
		return gerror.New("用户身份异常，请重新登录！")
	}
	if err = s.ensureBindTarget(ctx, memberId, in.Email); err != nil {
		return
	}
	if err = service.AdminMember().VerifyUnique(ctx, &adminin.VerifyUniqueInp{
		Id:    memberId,
		Where: g.Map{dao.AdminMember.Columns().Email: in.Email},
	}); err != nil {
		return gerror.Wrap(err, "校验邮箱唯一性失败")
	}
	return s.Send(ctx, &sysin.SendEmsInp{
		Event:      consts.EmsTemplateBind,
		Email:      in.Email,
		Scope:      sysin.CodeScopeBind,
		Target:     in.Email,
		OperatorId: memberId,
	})
}

// ensureBindTarget 一次读取当前账号的邮箱，确认账号存在且新旧目标不同。
func (s *sSysEmsLog) ensureBindTarget(ctx context.Context, memberId int64, target string) error {
	value, err := dao.AdminMember.Ctx(ctx).
		Fields(dao.AdminMember.Columns().Email).
		Where(dao.AdminMember.Columns().Id, memberId).
		Value()
	if err != nil {
		return gerror.Wrap(err, "读取当前绑定邮箱失败")
	}
	if value == nil || value.IsNil() {
		return gerror.New("用户信息不存在")
	}
	// 首次绑定时数据库可能保存 NULL 或空串，两者都视为未绑定。
	current := strings.TrimSpace(value.String())
	if current != "" && current == target {
		return gerror.New("新旧邮箱不能一样")
	}
	return nil
}

// Send 发送邮件
func (s *sSysEmsLog) Send(ctx context.Context, in *sysin.SendEmsInp) (err error) {
	if in == nil {
		return gerror.New("邮件发送参数不能为空")
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.Event == "" || in.Email == "" {
		return gerror.New("邮件事件或收件人不能为空")
	}
	scope := in.Scope
	if scope == "" {
		scope = sysin.CodeScopeBusiness
	}
	if scope != sysin.CodeScopeBusiness && scope != sysin.CodeScopeBind && scope != sysin.CodeScopeTest {
		return gerror.New("验证码用途不合法")
	}
	if scope == sysin.CodeScopeBind {
		in.Target = strings.TrimSpace(in.Target)
		if in.Target != in.Email || in.OperatorId <= 0 {
			return gerror.New("绑定目标或操作人不合法")
		}
	} else {
		in.Target = ""
		in.OperatorId = 0
	}
	in.Scope = scope

	// 限制发送频率要读取该收件人和事件的最新历史记录，包括升级前的明文验证码记录；
	// v2 摘要前缀只用于 VerifyCode 选择可核销记录，不能过滤掉历史发送时间。
	var models *entity.SysEmsLog
	cols := dao.SysEmsLog.Columns()
	if err = dao.SysEmsLog.Ctx(ctx).
		Where(cols.Event, in.Event).
		Where(cols.Email, in.Email).
		OrderDesc(cols.Id).
		Scan(&models); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}

	config, err := service.SysConfig().GetSmtp(ctx)
	if err != nil {
		return
	}

	in.Template, err = s.GetTemplate(ctx, in.Event, config)
	if err != nil {
		return
	}

	if err = s.AllowSend(ctx, models, in.Event, config); err != nil {
		return
	}

	if consts.IsCodeEmsTemplate(in.Event) && in.Code == "" {
		in.Code = grand.Digits(6)
	}

	view, err := s.newView(ctx, in, config)
	if err != nil {
		return
	}

	if in.TplData == nil {
		in.TplData = make(g.Map)
	}

	switch in.Event {
	// 富文本
	case consts.EmsTemplateText:
		if in.Content == "" {
			err = gerror.New("富文本类型邮件内容不能为空")
			return
		}
		in.TplData["content"] = in.Content
		in.Content, err = view.Parse(ctx, in.Template, in.TplData)
		if err != nil {
			return err
		}
	// 验证码、重置密码类
	default:
		in.Content, err = view.Parse(ctx, in.Template, in.TplData)
		if err != nil {
			return err
		}
	}

	subject, ok := consts.EmsSubjectMap[in.Event]
	if !ok {
		subject = simple.AppName(ctx)
	}

	err = ems.Send(config, in.Email, subject, in.Content)
	if err != nil {
		return
	}

	storedCode := in.Code
	if consts.IsCodeEmsTemplate(in.Event) && in.Code != "" {
		salt, saltErr := newCodeSalt()
		if saltErr != nil {
			return saltErr
		}
		storedCode, err = hashCode(ctx, in.Code, salt, in.Scope, in.Target, in.OperatorId)
		if err != nil {
			return
		}
	}

	var data = new(entity.SysEmsLog)
	data.Event = in.Event
	data.Email = in.Email
	data.Content = redactCodeInContent(in.Content, in.Code)
	data.Code = storedCode
	data.Times = 0
	data.Ip = location.GetClientIp(ghttp.RequestFromCtx(ctx))
	data.Status = consts.CodeStatusNotUsed
	data.CreatedAt = gtime.Now()
	data.UpdatedAt = gtime.Now()

	_, err = dao.SysEmsLog.Ctx(ctx).Data(data).Insert()
	return
}

func (s *sSysEmsLog) newView(ctx context.Context, in *sysin.SendEmsInp, config *model.EmailConfig) (view *gview.View, err error) {
	view = gview.New()
	err = view.SetConfig(gview.Config{
		Delimiters: g.Cfg().MustGet(ctx, "viewer.delimiters").Strings(),
	})
	if err != nil {
		return
	}

	// 富文本为自定义内容，可能不需要变量
	if in.Event == consts.EmsTemplateText {
		return
	}

	var (
		username string
		user     = contexts.GetUser(ctx)
		request  = ghttp.RequestFromCtx(ctx)
		ip       = location.GetClientIp(request)
	)

	loc, err := location.GetLocation(ctx, ip)
	if err != nil || loc == nil {
		// 归属地查询失败不阻断邮件模板渲染与发送
		g.Log().Debugf(ctx, "location.GetLocation clientIp:%v, err:%+v", ip, err)
		loc = new(location.IpLocationData)
	}

	cityLabel, err := location.ParseRegion(ctx, loc.ProvinceCode, loc.CityCode, 0)
	if err != nil {
		return
	}

	basic, err := service.SysConfig().GetBasic(ctx)
	if err != nil {
		return
	}

	if basic == nil {
		basic = new(model.BasicConfig)
		basic.Name = simple.AppName(ctx)
		basic.Domain = "https://hotgo.facms.cn"
		basic.Logo = "https://gmycos.facms.cn/haoka/attachment/images/2023-02-04/cq9kf7s66jt7hkpvbh.png"
		basic.SystemOpen = true
	}

	if user != nil {
		username = user.Username
	}

	// 公共变量
	view.Assigns(gview.Params{
		"code":      in.Code,                                           // 验证码
		"expires":   config.CodeExpire / 60,                            // 验证码有效期(分钟)
		"username":  username,                                          // 发送者用户名
		"name":      basic.Name,                                        // 网站名称
		"logo":      basic.Logo,                                        // 网站logo
		"domain":    basic.Domain,                                      // 网站域名
		"github":    "https://github.com/bufanyun/hotgo",               // github
		"os":        useragent.GetOs(request.Header.Get("User-Agent")), // 发送者操作系统
		"ip":        gstr.HideStr(ip, 30, `*`),                         // 发送者IP
		"cityLabel": cityLabel,                                         // IP归属地
	})

	// 重置密码
	if in.Event == consts.EmsTemplateResetPwd {
		var (
			passwordResetLink string
			resetToken        = charset.RandomCreateBytes(32)
		)
		if user != nil {
			switch user.App {
			// 后台用户
			case consts.AppAdmin:
				_, err = dao.AdminMember.Ctx(ctx).Where(dao.AdminMember.Columns().Id, user.Id).Data(g.Map{dao.AdminMember.Columns().PasswordResetToken: resetToken}).Update()
				if err != nil {
					return
				}
				passwordResetLink = fmt.Sprintf("%s/admin/passwordReset?token=%s", basic.Domain, resetToken)
			// 前台用户
			case consts.AppApi:
				// ...
			}
		}
		view.Assign("passwordResetLink", passwordResetLink)
	}
	return
}

// GetTemplate 获取指定邮件模板
func (s *sSysEmsLog) GetTemplate(ctx context.Context, template string, config *model.EmailConfig) (val string, err error) {
	if template == "" {
		err = gerror.New("模板不能为空")
		return
	}
	if config == nil {
		config, err = service.SysConfig().GetSmtp(ctx)
		if err != nil {
			return
		}
	}

	if len(config.Template) == 0 {
		err = gerror.New("管理员还没有配置任何模板！")
		return
	}

	for _, v := range config.Template {
		if v.Key == template {
			return v.Value, nil
		}
	}
	return
}

// AllowSend 是否允许发送
func (s *sSysEmsLog) AllowSend(ctx context.Context, models *entity.SysEmsLog, event string, config *model.EmailConfig) (err error) {
	// 富文本事件不限制
	if event == consts.EmsTemplateText {
		return
	}

	if config == nil {
		config, err = service.SysConfig().GetSmtp(ctx)
		if err != nil {
			return
		}
	}

	// IP日限不依赖历史记录，必须无条件校验，否则通过更换邮箱即可无限发送
	if config.MaxIpLimit > 0 {
		count, err := s.NowDayIpSendCount(ctx, event)
		if err != nil {
			return err
		}

		if count >= config.MaxIpLimit {
			err = gerror.New("今天发送短信过多，请次日后再试！")
			return err
		}
	}

	if models == nil {
		return
	}
	if models.CreatedAt == nil {
		return gerror.New("最近邮件发送记录缺少创建时间，无法安全检查发送间隔，请联系管理员核对")
	}

	if gtime.Now().Before(models.CreatedAt.Add(time.Second * time.Duration(config.MinInterval))) {
		err = gerror.New("发送频繁，请稍后再试！")
		return
	}
	return
}

// NowDayIpSendCount 当天IP累计发送次数
func (s *sSysEmsLog) NowDayIpSendCount(ctx context.Context, event string) (count int, err error) {
	return dao.SysEmsLog.Ctx(ctx).
		Where("ip", location.GetClientIp(ghttp.RequestFromCtx(ctx))).
		Where("event", event).
		WhereGTE("created_at", gtime.Now().Format("Y-m-d")).
		Count()
}

// VerifyCode 效验验证码
func (s *sSysEmsLog) VerifyCode(ctx context.Context, in *sysin.VerifyEmsCodeInp) (err error) {
	if in == nil {
		return gerror.New("验证码参数不能为空")
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.Event == "" {
		err = gerror.New("事件不能为空")
		return
	}
	if in.Email == "" {
		err = gerror.New("邮箱不能为空")
		return
	}
	if in.Code == "" {
		return gerror.New("验证码不能为空")
	}

	if in.Event == consts.EmsTemplateResetPwd || in.Event == consts.EmsTemplateText {
		err = gerror.Newf("事件类型无需验证:%v", in.Event)
		return
	}
	if in.Event == consts.EmsTemplateCode {
		return gerror.New("该验证码不能用于业务核销")
	}

	config, err := service.SysConfig().GetSmtp(ctx)
	if err != nil {
		return
	}

	// 绑定操作人由登录上下文决定；客户端传入的核销人/标记字段不存在。
	scope, target, operatorId := sysin.CodeScopeBusiness, "", int64(0)
	if in.Event == consts.EmsTemplateBind {
		scope = sysin.CodeScopeBind
		target = in.Email
		operatorId = contexts.GetUserId(ctx)
		if operatorId <= 0 {
			return gerror.New("用户身份异常，请重新登录！")
		}
	}

	var models *entity.SysEmsLog
	cols := dao.SysEmsLog.Columns()
	if err = dao.SysEmsLog.Ctx(ctx).
		Where(cols.Event, in.Event).
		Where(cols.Email, in.Email).
		WhereLike(cols.Code, codeDigestPrefix+"%").
		OrderDesc(cols.Id).
		Scan(&models); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return err
	}

	if models == nil {
		err = gerror.New("验证码错误")
		return
	}

	if models.Times >= 10 {
		err = gerror.New("验证码错误次数过多，请重新发送！")
		return
	}

	if models.Status == consts.CodeStatusUsed {
		err = gerror.New("验证码已使用，请重新发送！")
		return
	}

	if gtime.Now().After(models.CreatedAt.Add(time.Second * time.Duration(config.CodeExpire))) {
		err = gerror.New("验证码已过期，请重新发送")
		return
	}

	if !verifyCodeDigest(ctx, models.Code, in.Code, scope, target, operatorId) {
		_, _ = dao.SysEmsLog.Ctx(ctx).WherePri(models.Id).Increment(cols.Times, 1)
		err = gerror.New("验证码错误！")
		return
	}

	// 所有验证码统一原子消费，防止并发请求同时通过"未使用"检查导致重放
	mod := dao.SysEmsLog.Ctx(ctx).Where(cols.Id, models.Id).
		Where(cols.Status, consts.CodeStatusNotUsed).
		Where(cols.Times, models.Times)
	result, err := mod.Data(g.Map{
		cols.Times:     models.Times + 1,
		cols.Status:    consts.CodeStatusUsed,
		cols.UpdatedAt: gtime.Now(),
	}).Update()
	if err != nil {
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return
	}
	if affected == 0 {
		err = gerror.New("验证码已使用，请重新发送！")
	}
	return
}
