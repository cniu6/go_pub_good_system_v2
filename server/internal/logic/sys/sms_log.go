// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/grand"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/location"
	"hotgo/internal/library/sms"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
	"hotgo/utility/validate"
)

type sSysSmsLog struct{}

func NewSysSmsLog() *sSysSmsLog {
	return &sSysSmsLog{}
}

func init() {
	service.RegisterSysSmsLog(NewSysSmsLog())
}

// Delete 删除
func (s *sSysSmsLog) Delete(ctx context.Context, in *sysin.SmsLogDeleteInp) (err error) {
	_, err = dao.SysSmsLog.Ctx(ctx).WherePri(in.Id).Delete()
	return
}

// View 获取指定字典类型信息
func (s *sSysSmsLog) View(ctx context.Context, in *sysin.SmsLogViewInp) (res *sysin.SmsLogViewModel, err error) {
	if err = dao.SysSmsLog.Ctx(ctx).WherePri(in.Id).Scan(&res); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}
	return
}

// List 获取列表
func (s *sSysSmsLog) List(ctx context.Context, in *sysin.SmsLogListInp) (list []*sysin.SmsLogListModel, totalCount int, err error) {
	mod := dao.SysSmsLog.Ctx(ctx)
	cols := dao.SysSmsLog.Columns()

	if in.Mobile != "" {
		mod = mod.WhereLike(cols.Mobile, "%"+in.Mobile+"%")
	}

	if in.Ip != "" {
		mod = mod.Where(cols.Ip, in.Ip)
	}

	if in.Event != "" {
		mod = mod.Where(cols.Event, in.Event)
	}

	if in.Status > 0 {
		mod = mod.Where(cols.Status, in.Status)
	}

	if len(in.CreatedAt) == 2 {
		mod = mod.WhereBetween(cols.CreatedAt, in.CreatedAt[0], in.CreatedAt[1])
	}

	totalCount, err = mod.Count()
	if err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}

	if totalCount == 0 {
		return
	}

	if err = mod.Page(in.Page, in.PerPage).OrderDesc(cols.Id).Scan(&list); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}
	return
}

// SendBindCode 向用户指定的新手机号发送绑定验证码，首次绑定和换绑共用目标值。
func (s *sSysSmsLog) SendBindCode(ctx context.Context, in *sysin.SendBindSmsInp) (err error) {
	if in == nil {
		return gerror.New("换绑手机号不能为空")
	}
	if err = in.Filter(ctx); err != nil {
		return
	}
	memberId := contexts.GetUserId(ctx)
	if memberId <= 0 {
		return gerror.New("用户身份异常，请重新登录！")
	}
	if err = s.ensureBindTarget(ctx, memberId, in.Mobile); err != nil {
		return
	}
	if err = service.AdminMember().VerifyUnique(ctx, &adminin.VerifyUniqueInp{
		Id:    memberId,
		Where: g.Map{dao.AdminMember.Columns().Mobile: in.Mobile},
	}); err != nil {
		return gerror.Wrap(err, "校验手机号唯一性失败")
	}
	return s.SendCode(ctx, &sysin.SendCodeInp{
		Event:      consts.SmsTemplateBind,
		Mobile:     in.Mobile,
		Scope:      sysin.CodeScopeBind,
		Target:     in.Mobile,
		OperatorId: memberId,
	})
}

// ensureBindTarget 一次读取当前账号的手机号，确认账号存在且新旧目标不同。
func (s *sSysSmsLog) ensureBindTarget(ctx context.Context, memberId int64, target string) error {
	value, err := dao.AdminMember.Ctx(ctx).
		Fields(dao.AdminMember.Columns().Mobile).
		Where(dao.AdminMember.Columns().Id, memberId).
		Value()
	if err != nil {
		return gerror.Wrap(err, "读取当前绑定手机号失败")
	}
	if value == nil || value.IsNil() {
		return gerror.New("用户信息不存在")
	}
	// 首次绑定时数据库可能保存 NULL 或空串，两者都视为未绑定。
	current := strings.TrimSpace(value.String())
	if current != "" && current == target {
		return gerror.New("新旧手机号不能一样")
	}
	return nil
}

// SendCode 发送验证码
func (s *sSysSmsLog) SendCode(ctx context.Context, in *sysin.SendCodeInp) (err error) {
	if in == nil {
		return gerror.New("短信发送参数不能为空")
	}
	in.Mobile = strings.TrimSpace(in.Mobile)
	if in.Event == "" {
		err = gerror.New("事件不能为空")
		return
	}
	if !validate.IsChineseMobile(in.Mobile) {
		return gerror.New("手机号码不正确")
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
		if in.Target != in.Mobile {
			return gerror.New("绑定目标与接收号码不一致")
		}
		if in.OperatorId <= 0 {
			return gerror.New("绑定操作人不能为空")
		}
	} else {
		in.Target = ""
		in.OperatorId = 0
	}
	// 测试事件强制使用隔离用途，避免测试码被业务接口核销。
	if in.Event == consts.SmsTemplateCode && scope == sysin.CodeScopeTest {
		// 保留测试用途
	} else if in.Event == consts.SmsTemplateCode && scope != sysin.CodeScopeTest {
		return gerror.New("通用验证码不能用于业务发送")
	}
	in.Scope = scope

	// 限制发送频率要读取该号码和事件的最新历史记录，包括升级前的明文验证码记录；
	// v2 摘要前缀只用于 VerifyCode 选择可核销记录，不能过滤掉历史发送时间。
	var models *entity.SysSmsLog
	if err = dao.SysSmsLog.Ctx(ctx).
		Where(dao.SysSmsLog.Columns().Event, in.Event).
		Where(dao.SysSmsLog.Columns().Mobile, in.Mobile).
		OrderDesc(dao.SysSmsLog.Columns().Id).
		Scan(&models); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
	}

	config, err := service.SysConfig().GetSms(ctx)
	if err != nil {
		return
	}

	if in.Template, err = s.GetTemplate(ctx, in.Event, config); err != nil {
		return
	}

	if err = s.AllowSend(ctx, models, in.Event, config); err != nil {
		return
	}

	in.Code = grand.Digits(6)

	drive, err := sms.New(config.SmsDrive)
	if err != nil {
		return gerror.Wrap(err, "初始化短信驱动失败")
	}
	if err = drive.SendCode(ctx, in); err != nil {
		return
	}

	salt, err := newCodeSalt()
	if err != nil {
		return
	}
	storedCode, err := hashCode(ctx, in.Code, salt, in.Scope, in.Target, in.OperatorId)
	if err != nil {
		return
	}

	var data = new(entity.SysSmsLog)
	data.Event = in.Event
	data.Mobile = in.Mobile
	data.Code = storedCode
	data.Times = 0
	data.Ip = location.GetClientIp(ghttp.RequestFromCtx(ctx))
	data.Status = consts.CodeStatusNotUsed
	data.CreatedAt = gtime.Now()
	data.UpdatedAt = gtime.Now()

	_, err = dao.SysSmsLog.Ctx(ctx).Data(data).Insert()
	return
}

// GetTemplate 获取指定短信模板
func (s *sSysSmsLog) GetTemplate(ctx context.Context, template string, config *model.SmsConfig) (val string, err error) {
	if template == "" {
		err = gerror.New("模板不能为空")
		return
	}
	if config == nil {
		config, err = service.SysConfig().GetSms(ctx)
		if err != nil {
			return
		}
	}

	switch config.SmsDrive {
	case consts.SmsDriveAliYun:
		if len(config.AliYunTemplate) == 0 {
			err = gerror.New("管理员还没有配置任何阿里云短信模板！")
			return
		}

		for _, v := range config.AliYunTemplate {
			if v.Key == template {
				return v.Value, nil
			}
		}

	case consts.SmsDriveTencent:
		if len(config.TencentTemplate) == 0 {
			err = gerror.New("管理员还没有配置任何腾讯云短信模板！")
			return
		}

		for _, v := range config.TencentTemplate {
			if v.Key == template {
				return v.Value, nil
			}
		}
	default:
		err = gerror.Newf("暂不支持短信驱动:%v", config.SmsDrive)
		return
	}
	return
}

// AllowSend 是否允许发送
func (s *sSysSmsLog) AllowSend(ctx context.Context, models *entity.SysSmsLog, event string, config *model.SmsConfig) (err error) {
	if config == nil {
		if config, err = service.SysConfig().GetSms(ctx); err != nil {
			return
		}
	}

	// IP日限不依赖历史记录，必须无条件校验，否则通过更换手机号/邮箱即可无限发送
	if config.SmsMaxIpLimit > 0 {
		count, err := s.NowDayIpSendCount(ctx, event)
		if err != nil {
			return err
		}

		if count >= config.SmsMaxIpLimit {
			err = gerror.New("今天发送短信过多，请次日后再试！")
			return err
		}
	}

	if models == nil {
		return
	}
	if models.CreatedAt == nil {
		return gerror.New("最近短信发送记录缺少创建时间，无法安全检查发送间隔，请联系管理员核对")
	}

	if gtime.Now().Before(models.CreatedAt.Add(time.Second * time.Duration(config.SmsMinInterval))) {
		err = gerror.New("发送频繁，请稍后再试！")
		return
	}
	return
}

// NowDayIpSendCount 当天IP累计发送次数
func (s *sSysSmsLog) NowDayIpSendCount(ctx context.Context, event string) (count int, err error) {
	return dao.SysSmsLog.Ctx(ctx).
		Where("ip", location.GetClientIp(ghttp.RequestFromCtx(ctx))).
		Where("event", event).
		WhereGTE("created_at", gtime.Now().Format("Y-m-d")).
		Count()
}

// VerifyCode 效验验证码
func (s *sSysSmsLog) VerifyCode(ctx context.Context, in *sysin.VerifyCodeInp) (err error) {
	if in == nil {
		return gerror.New("验证码参数不能为空")
	}
	in.Mobile = strings.TrimSpace(in.Mobile)
	if in.Event == "" {
		err = gerror.New("事件不能为空")
		return
	}
	if !validate.IsChineseMobile(in.Mobile) {
		return gerror.New("手机号码不正确")
	}
	if in.Code == "" {
		return gerror.New("验证码不能为空")
	}

	config, err := service.SysConfig().GetSms(ctx)
	if err != nil {
		return
	}

	// 绑定操作人由登录上下文决定；客户端传入的核销人/标记字段不存在。
	scope, target, operatorId := sysin.CodeScopeBusiness, "", int64(0)
	if in.Event == consts.SmsTemplateBind {
		scope = sysin.CodeScopeBind
		target = in.Mobile
		operatorId = contexts.GetUserId(ctx)
		if operatorId <= 0 {
			return gerror.New("用户身份异常，请重新登录！")
		}
	} else if in.Event == consts.SmsTemplateCode {
		return gerror.New("该验证码不能用于业务核销")
	}

	var models *entity.SysSmsLog
	cols := dao.SysSmsLog.Columns()
	if err = dao.SysSmsLog.Ctx(ctx).
		Where(cols.Event, in.Event).
		Where(cols.Mobile, in.Mobile).
		WhereLike(cols.Code, codeDigestPrefix+"%").
		OrderDesc(cols.Id).
		Scan(&models); err != nil {
		err = gerror.Wrap(err, consts.ErrorORM)
		return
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

	if gtime.Now().After(models.CreatedAt.Add(time.Second * time.Duration(config.SmsCodeExpire))) {
		err = gerror.New("验证码已过期，请重新发送")
		return
	}

	if !verifyCodeDigest(ctx, models.Code, in.Code, scope, target, operatorId) {
		_, _ = dao.SysSmsLog.Ctx(ctx).WherePri(models.Id).Increment(cols.Times, 1)
		err = gerror.New("验证码错误！")
		return
	}

	// 所有验证码统一原子消费，防止并发请求同时通过"未使用"检查导致重放
	mod := dao.SysSmsLog.Ctx(ctx).WherePri(models.Id).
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
