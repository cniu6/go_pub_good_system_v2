// Package common
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package common

import (
	"context"

	"github.com/gogf/gf/v2/i18n/gi18n"
	"hotgo/api/admin/common"
	"hotgo/internal/consts"
	"hotgo/internal/library/captcha"
	"hotgo/internal/library/geetest"
	"hotgo/internal/library/token"
	"hotgo/internal/service"
	"hotgo/utility/simple"
	"hotgo/utility/validate"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/text/gstr"
	"github.com/gogf/gf/v2/util/gconv"
	"github.com/gogf/gf/v2/util/gmode"
)

var Site = cSite{}

type cSite struct{}

// Ping ping
func (c *cSite) Ping(_ context.Context, _ *common.SitePingReq) (res *common.SitePingRes, err error) {
	return
}

// Config 获取配置
func (c *cSite) Config(ctx context.Context, _ *common.SiteConfigReq) (res *common.SiteConfigRes, err error) {
	request := ghttp.RequestFromCtx(ctx)
	res = &common.SiteConfigRes{
		Version: consts.VersionApp,
		WsAddr:  c.getWsAddr(ctx, request),
		Domain:  c.getDomain(ctx, request),
		Mode:    gmode.Mode(),
	}
	return
}

func (c *cSite) getWsAddr(ctx context.Context, request *ghttp.Request) string {
	path := simple.RouterPrefix(ctx, consts.AppWebSocket)
	if g.Cfg().MustGet(ctx, "router.websocket.sameOrigin", false).Bool() {
		// TLS 可能终止在反向代理；只返回实际注册路径，由浏览器确定外部域名、端口和协议。
		return path
	}

	// 如果是本地IP访问，则认为是调试模式，走实际请求地址，否则走配置中的地址
	// 尝试读取hostname，兼容本地运行模式
	ip := ghttp.RequestFromCtx(ctx).GetHeader("hostname")
	if len(ip) == 0 {
		ip = ghttp.RequestFromCtx(ctx).GetHost()
	}

	if validate.IsLocalIPAddr(ip) {
		return "ws://" + ip + ":" + gstr.StrEx(request.Host, ":") + path
	}

	basic, err := service.SysConfig().GetBasic(ctx)
	if err != nil || basic == nil {
		return ""
	}
	return basic.WsAddr
}

func (c *cSite) getDomain(ctx context.Context, request *ghttp.Request) string {
	// 如果是本地IP访问，则认为是调试模式，走实际请求地址，否则走配置中的地址
	// 尝试读取hostname，兼容本地运行模式
	ip := ghttp.RequestFromCtx(ctx).GetHeader("hostname")
	if len(ip) == 0 {
		ip = ghttp.RequestFromCtx(ctx).GetHost()
	}

	if validate.IsLocalIPAddr(ip) {
		return "http://" + ip + ":" + gstr.StrEx(request.Host, ":")
	}

	basic, err := service.SysConfig().GetBasic(ctx)
	if err != nil || basic == nil {
		return ""
	}
	return basic.Domain
}

// LoginConfig 登录配置
func (c *cSite) LoginConfig(ctx context.Context, _ *common.SiteLoginConfigReq) (res *common.SiteLoginConfigRes, err error) {
	res = new(common.SiteLoginConfigRes)
	login, err := service.SysConfig().GetLogin(ctx)
	if err != nil {
		return
	}

	// 密钥不下发前端
	login.GeetestKey = ""
	res.LoginConfig = login
	res.I18nSwitch = g.Cfg().MustGet(ctx, "system.i18n.switch", true).Bool()
	res.DefaultLanguage = g.Cfg().MustGet(ctx, "system.i18n.defaultLanguage", consts.SysDefaultLanguage).String()
	res.ProjectName = gi18n.T(ctx, "HotGo管理系统")
	return
}

// Captcha 登录验证码
func (c *cSite) Captcha(ctx context.Context, _ *common.LoginCaptchaReq) (res *common.LoginCaptchaRes, err error) {
	loginConf, err := service.SysConfig().GetLogin(ctx)
	if err != nil {
		return
	}
	res = &common.LoginCaptchaRes{}
	if loginConf.CaptchaType != consts.CaptchaTypeGeetest {
		res.Cid, res.Base64 = captcha.Generate(ctx, loginConf.CaptchaType)
	}
	return
}

// Register 账号注册
func (c *cSite) Register(ctx context.Context, req *common.RegisterReq) (res *common.RegisterRes, err error) {
	err = service.AdminSite().Register(ctx, &req.RegisterInp)
	return
}

// IsLock 由客户端传，只有带同账号有效后台 token 才算锁屏解锁
func canSkipCaptcha(ctx context.Context, username string) bool {
	// simple.IsDemo 缺省为 true，安全放行不能依赖缺省
	if g.Cfg().MustGet(ctx, "system.isDemo").Bool() {
		return true
	}

	r := g.RequestFromCtx(ctx)
	if r == nil {
		return false
	}
	// 解锁校验不能顺带续期，单端登录下会与新签的 token 竞争
	user, err := token.PeekLoginUser(r)
	if err != nil || user == nil {
		return false
	}
	return user.App == consts.AppAdmin && user.Username == username
}

// AccountLogin 账号登录
func (c *cSite) AccountLogin(ctx context.Context, req *common.AccountLoginReq) (res *common.AccountLoginRes, err error) {
	login, err := service.SysConfig().GetLogin(ctx)
	if err != nil {
		return
	}

	if login.CaptchaSwitch == consts.StatusEnabled && !(req.IsLock && canSkipCaptcha(ctx, req.Username)) {
		if login.CaptchaType == consts.CaptchaTypeGeetest {
			// 极验滑块验证，服务端二次校验前端回传参数
			err = geetest.Verify(ctx, login.GeetestId, login.GeetestKey, &geetest.Params{
				LotNumber:     req.LotNumber,
				CaptchaOutput: req.CaptchaOutput,
				PassToken:     req.PassToken,
				GenTime:       req.GenTime,
				CaptchaId:     req.CaptchaId,
			})
		} else if !captcha.Verify(req.Cid, req.Code) {
			// 校验 验证码
			err = gerror.New("验证码错误")
		}
		if err != nil {
			return
		}
	}

	model, err := service.AdminSite().AccountLogin(ctx, &req.AccountLoginInp)
	if err != nil {
		return
	}

	err = gconv.Scan(model, &res)
	return
}

// MobileLogin 手机号登录
func (c *cSite) MobileLogin(ctx context.Context, req *common.MobileLoginReq) (res *common.MobileLoginRes, err error) {
	model, err := service.AdminSite().MobileLogin(ctx, &req.MobileLoginInp)
	if err != nil {
		return
	}

	err = gconv.Scan(model, &res)
	return
}

// Logout 注销登录
func (c *cSite) Logout(ctx context.Context, _ *common.LoginLogoutReq) (res *common.LoginLogoutRes, err error) {
	err = token.Logout(ghttp.RequestFromCtx(ctx))
	return
}

// Session 登录会话管理，仅在 AdminAuth 之后绑定，避免公开 Site 自动暴露会话与登录模式接口。
var Session = cSession{}

type cSession struct{}

// currentAuthorization 从请求中提取当前令牌，仅用于识别当前会话，不下发到业务逻辑之外的响应。
func currentAuthorization(ctx context.Context) string {
	r := ghttp.RequestFromCtx(ctx)
	if r == nil {
		return ""
	}
	return token.GetAuthorization(r)
}

// SessionList 登录设备列表
func (c *cSession) SessionList(ctx context.Context, req *common.LoginSessionListReq) (res *common.LoginSessionListRes, err error) {
	req.Authorization = currentAuthorization(ctx)
	list, err := service.SysLoginSession().List(ctx, &req.LoginSessionListInp)
	if err != nil {
		return
	}
	res = new(common.LoginSessionListRes)
	res.List = list
	return
}

// KickSession 踢出登录设备
func (c *cSession) KickSession(ctx context.Context, req *common.LoginSessionKickReq) (res *common.LoginSessionKickRes, err error) {
	req.Authorization = currentAuthorization(ctx)
	err = service.SysLoginSession().Kick(ctx, &req.KickSessionInp)
	return
}

// UpdateLoginMode 更新登录模式（仅超管）
func (c *cSession) UpdateLoginMode(ctx context.Context, req *common.UpdateLoginModeReq) (res *common.UpdateLoginModeRes, err error) {
	res = new(common.UpdateLoginModeRes)
	res.RevocationPending, err = service.SysLoginSession().UpdateLoginMode(ctx, &req.UpdateLoginModeInp)
	return
}
