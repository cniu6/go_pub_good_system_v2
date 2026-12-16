// Package common
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package common

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gmeta"
	"hotgo/api/admin/common"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/response"
	"hotgo/internal/library/token"
	"hotgo/internal/library/wechat"
	"hotgo/internal/model/input/commonin"
	"hotgo/internal/service"
	nurl "net/url"
	"time"
)

type sCommonWechat struct{}

const wechatAuthorizeStateTTL = 10 * time.Minute

// AuthorizeCallState 微信授权回调参数
type AuthorizeCallState struct {
	State        string      `json:"state"         dc:"state"`
	CacheKey     string      `json:"cacheKey"`
	MemberId     int64       `json:"memberId"      dc:"管理员ID"`
	Type         string      `json:"type"          dc:"授权类型"`
	SyncRedirect string      `json:"syncRedirect"  dc:"同步跳转地址"`
	Tick         *gtime.Time `json:"tick"          dc:"标记授权时间"`
}

func NewCommonWechat() *sCommonWechat {
	return &sCommonWechat{}
}

func init() {
	service.RegisterCommonWechat(NewCommonWechat())
}

// Authorize 微信用户授权
func (s *sCommonWechat) Authorize(ctx context.Context, in *commonin.WechatAuthorizeInp) (res *commonin.WechatAuthorizeModel, err error) {
	basic, err := service.SysConfig().GetBasic(ctx)
	if err != nil {
		return
	}

	var (
		prefix      = g.Cfg().MustGet(ctx, "router.admin.prefix", "/admin").String()
		path        = gmeta.Get(common.WechatAuthorizeCallReq{}, "path").String()
		redirectUri = basic.Domain + prefix + path
		memberId    = contexts.GetUserId(ctx)
		cacheKey    string
		state       string
		scope       string
	)

	if memberId <= 0 || in.Authorization == "" {
		err = gerror.New("获取用户信息失败！")
		return
	}
	cacheKey = s.GetCacheKey(in.Type, token.GetAuthKey(in.Authorization))
	state = rand.Text()

	switch in.Type {
	case consts.WechatAuthorizeOpenId: // 设置openid
		scope = consts.WechatScopeBase
	case consts.WechatAuthorizeBindLogin: // 绑定微信登录
		scope = consts.WechatScopeUserinfo
	default:
		err = gerror.New("无效的授权方式！")
		return
	}

	// 校验同步跳转地址，防止开放重定向被用于钓鱼
	if err = checkSyncRedirect(in.SyncRedirect, basic.Domain); err != nil {
		return
	}

	url, err := wechat.GetOauthURL(ctx, redirectUri, scope, state)
	if err != nil {
		return
	}

	if err = cache.Instance().Set(ctx, wechatAuthorizeStateKey(state), &AuthorizeCallState{
		State:        state,
		CacheKey:     cacheKey,
		MemberId:     memberId,
		Type:         in.Type,
		SyncRedirect: in.SyncRedirect,
		Tick:         gtime.Now(),
	}, wechatAuthorizeStateTTL); err != nil {
		return nil, gerror.Wrap(err, "保存微信授权状态失败")
	}
	res = &commonin.WechatAuthorizeModel{Url: url}
	return
}

func (s *sCommonWechat) AuthorizeCall(ctx context.Context, in *commonin.WechatAuthorizeCallInp) (res *commonin.WechatAuthorizeCallModel, err error) {
	data, ok, err := s.takeAuthorizeState(ctx, in.State)
	if err != nil {
		return nil, gerror.Wrap(err, "读取微信授权状态失败")
	}
	if !ok {
		err = gerror.New("授权无效或已过期，请重试")
		return
	}

	tk, err := wechat.GetUserAccessToken(ctx, in.Code)
	if err != nil {
		return
	}

	switch data.Type {
	case consts.WechatAuthorizeOpenId: // 设置openid
		if tk.OpenID == "" {
			return nil, gerror.New("微信未返回用户标识，请重新授权")
		}
		if err = cache.Instance().Set(ctx, data.CacheKey, tk.OpenID, 7*24*time.Hour); err != nil {
			return nil, gerror.Wrap(err, "保存微信授权结果失败，请重新授权")
		}
	case consts.WechatAuthorizeBindLogin: // 绑定微信登录
		// ...
	default:
		err = gerror.New("无效的授权方式！")
		return
	}

	response.Redirect(g.RequestFromCtx(ctx), data.SyncRedirect)
	return
}

func wechatAuthorizeStateKey(state string) string {
	return consts.CacheWechatAuthState + ":" + state
}

// takeAuthorizeState 读取与删除由同一缓存操作完成，回调跨实例时也只能消费一次。
func (s *sCommonWechat) takeAuthorizeState(ctx context.Context, state string) (*AuthorizeCallState, bool, error) {
	if state == "" || len(state) > 64 || strings.Contains(state, ":") {
		return nil, false, nil
	}
	value, err := cache.Take(ctx, wechatAuthorizeStateKey(state))
	if err != nil || value == nil || value.IsNil() {
		return nil, false, err
	}
	var data AuthorizeCallState
	if err = value.Scan(&data); err != nil {
		return nil, false, err
	}
	if data.State != state || data.CacheKey == "" || data.Tick == nil || !data.Tick.After(gtime.Now().Add(-wechatAuthorizeStateTTL)) {
		return nil, false, nil
	}
	return &data, true, nil
}

// GetOpenId 从缓存中获取临时openid
func (s *sCommonWechat) GetOpenId(ctx context.Context) (openId string, err error) {
	request := ghttp.RequestFromCtx(ctx)
	key := s.GetCacheKey(consts.WechatAuthorizeOpenId, token.GetAuthKey(token.GetAuthorization(request)))
	date, err := cache.Instance().Get(ctx, key)
	if err != nil {
		err = gerror.Newf("GetOpenId err:%+v", err.Error())
		return
	}
	openId = date.String()
	return
}

func (s *sCommonWechat) GetCacheKey(typ, ak string) string {
	return fmt.Sprintf("%v:%v", typ, ak)
}

// checkSyncRedirect 校验授权完成后的同步跳转地址，仅允许安全的相对路径或本站 HTTP(S) 地址。
func checkSyncRedirect(redirect, domain string) error {
	if redirect == "" || strings.TrimSpace(redirect) != redirect || !utf8.ValidString(redirect) {
		return gerror.New("同步跳转地址格式不正确")
	}
	for _, r := range redirect {
		if r < 0x20 || r == 0x7f {
			return gerror.New("同步跳转地址不合法")
		}
	}

	// Backslashes and encoded backslashes are normalized by browsers and can turn
	// an apparently relative Location into a protocol-relative external URL.
	lower := strings.ToLower(redirect)
	if strings.ContainsAny(redirect, `\\`) || strings.Contains(lower, "%5c") {
		return gerror.New("同步跳转地址不合法")
	}
	decoded, err := nurl.PathUnescape(redirect)
	if err != nil || strings.HasPrefix(decoded, "//") || strings.HasPrefix(decoded, `\\`) {
		return gerror.New("同步跳转地址不合法")
	}

	u, err := nurl.Parse(redirect)
	if err != nil {
		return gerror.New("同步跳转地址格式不正确")
	}
	if u.User != nil {
		return gerror.New("同步跳转地址不合法")
	}

	base, err := nurl.Parse(domain)
	if err != nil || base.Host == "" || base.Scheme == "" {
		return gerror.New("站点域名配置不正确")
	}

	// Relative URLs must not carry a scheme or authority. This rejects
	// javascript:, data:, protocol-relative, and malformed authority forms.
	if u.Host == "" {
		if u.Scheme != "" || strings.HasPrefix(redirect, "//") {
			return gerror.New("同步跳转地址不合法")
		}
		return nil
	}

	if !strings.EqualFold(u.Scheme, base.Scheme) ||
		(!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) ||
		!strings.EqualFold(u.Host, base.Host) {
		return gerror.New("同步跳转地址必须为本站地址")
	}
	return nil
}
