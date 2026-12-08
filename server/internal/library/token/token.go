// Package token
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package token

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/crypto/gmd5"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gconv"
	"github.com/gogf/gf/v2/util/grand"
	"github.com/golang-jwt/jwt/v5"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache"
	"hotgo/internal/model"
	"hotgo/utility/simple"
	"time"
)

type Claims struct {
	*model.Identity
	jwt.RegisteredClaims
}

// LoginMeta 单次登录的元数据，用于记录登录设备、IP、登录时间，以及按会话单独踢出
type LoginMeta struct {
	IP        string
	UserAgent string
}

// Token 令牌缓存值
type Token struct {
	ExpireAt     int64  `json:"exp"` // token过期时间
	RefreshAt    int64  `json:"ra"`  // 刷新时间
	RefreshCount int64  `json:"rc"`  // 刷新次数
	Version      int64  `json:"ver"` // 登录实例标识，防止续期覆盖其他登录
	Epoch        string `json:"ep"`  // 登录世代，改密/禁用时变化，使该用户全部旧令牌立即失效
	LoginAt      int64  `json:"la"`  // 本次登录时间
	IP           string `json:"ip"`  // 本次登录IP
	UserAgent    string `json:"ua"`  // 本次登录设备信息
}

// SessionInfo 会话列表项，供当前用户查看并踢掉指定设备
type SessionInfo struct {
	Token        string `json:"token"`     // 会话令牌，踢出时回传给服务端
	LoginAt      int64  `json:"loginAt"`   // 登录时间
	ExpireAt     int64  `json:"expireAt"`  // 过期时间
	IP           string `json:"ip"`        // 登录IP
	UserAgent    string `json:"userAgent"` // 设备信息
	Current      bool   `json:"current"`   // 是否为当前会话
	RefreshCount int64  `json:"refreshCount"`
}

var (
	config          *model.TokenConfig
	configMu        sync.RWMutex
	errorLogin      = gerror.New("登录身份已失效，请重新登录！")
	errorMultiLogin = gerror.New("账号已在其他地方登录，如非本人操作请及时修改登录密码！")
	// 进程内续期锁：Memory/File 适配器没有原子条件写，靠它串行化同进程的续期与注销
	refreshLocks = sync.Map{}
)

// lockRefresh 返回指定用户的续期互斥锁，保证同进程内续期、注销、改密不会互相覆盖
func lockRefresh(app string, userId int64) *sync.Mutex {
	key := fmt.Sprintf("%v:%v", app, userId)
	actual, _ := refreshLocks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// SetConfig 替换令牌配置。后台切换登录模式时会并发调用，必须加锁保护。
func SetConfig(c *model.TokenConfig) {
	configMu.Lock()
	defer configMu.Unlock()
	config = c
}

// currentConfig 读取令牌配置快照，避免并发读到一个正在被替换的指针
func currentConfig() *model.TokenConfig {
	configMu.RLock()
	defer configMu.RUnlock()
	return config
}

func GetConfig() *model.TokenConfig {
	return currentConfig()
}

// Login 登录
func Login(ctx context.Context, user *model.Identity, meta ...*LoginMeta) (string, int64, error) {
	cfg := currentConfig()
	if cfg == nil {
		return "", 0, gerror.New("登录配置未初始化")
	}

	// 同一用户多次登录必须得到不同的令牌，否则多端会话会共用一枚 token，
	// 踢出其中一台设备时会连带踢掉其他设备。
	claims := Claims{
		user,
		jwt.RegisteredClaims{
			ID:       grand.S(16),
			IssuedAt: jwt.NewNumericDate(time.Now()),
		},
	}

	header, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.SecretKey))
	if err != nil {
		return "", 0, err
	}

	var (
		now = gtime.Now()
		// 认证key
		authKey = GetAuthKey(header)
		// 登录token
		tokenKey = GetTokenKey(user.App, authKey)
		// 身份绑定
		bindKey = GetBindKey(user.App, user.Id)
	)
	duration := time.Second * gconv.Duration(cfg.Expires)

	// 每个令牌带上当前登录世代；改密/禁用会切换世代，旧令牌随即失效
	epoch, err := currentEpoch(ctx, user.App, user.Id)
	if err != nil {
		return "", 0, err
	}

	token := &Token{
		ExpireAt:     now.Unix() + cfg.Expires,
		RefreshAt:    now.Unix(),
		RefreshCount: 0,
		Version:      now.UnixNano(),
		Epoch:        epoch,
		LoginAt:      now.Unix(),
	}
	if len(meta) > 0 && meta[0] != nil {
		token.IP = meta[0].IP
		token.UserAgent = meta[0].UserAgent
	}

	if err = cache.Instance().Set(ctx, tokenKey, token, duration); err != nil {
		return "", 0, err
	}

	// 多端登录时维护会话列表，用户可查看并踢掉指定设备；单端登录只保留身份绑定
	if cfg.MultiLogin {
		if err = addSession(ctx, user.App, user.Id, header, token, duration); err != nil {
			g.Log().Warningf(ctx, "记录登录会话失败 uid:%v err:%+v", user.Id, err)
		}
	} else {
		// 单端登录：踢掉此前所有会话记录，避免设备列表残留
		_ = clearSessions(ctx, user.App, user.Id)
	}

	if err = cache.Instance().Set(ctx, bindKey, tokenKey, duration); err != nil {
		return "", 0, err
	}
	return header, cfg.Expires, nil
}

// RevokeUser 使指定用户的所有已签发 token 失效（改密、禁用等场景）。
// 通过切换登录世代让该用户全部旧令牌立即失效：即使某条会话记录缺失、
// 或令牌仍在其他实例上，也会在解析时因世代不符被拒绝，不依赖自然过期。
func RevokeUser(ctx context.Context, app string, userId int64) error {
	lock := lockRefresh(app, userId)
	lock.Lock()
	defer lock.Unlock()

	// 先切换世代，再清理物理令牌；即便清理中途失败，旧令牌也已失效
	epoch := fmt.Sprintf("%d", gtime.Now().UnixNano())
	if err := cache.Instance().Set(ctx, GetEpochKey(app, userId), epoch, 0); err != nil {
		return err
	}

	sessions, err := listSessionsUnsafe(ctx, app, userId)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if _, err = cache.Instance().Remove(ctx, GetTokenKey(app, GetAuthKey(s.Token))); err != nil {
			return err
		}
	}
	_, err = cache.Instance().Remove(ctx, GetBindKey(app, userId), GetSessionKey(app, userId))
	return err
}

// currentEpoch 读取用户的当前登录世代，未设置时返回空字符串
func currentEpoch(ctx context.Context, app string, userId int64) (string, error) {
	value, err := cache.Instance().Get(ctx, GetEpochKey(app, userId))
	if err != nil {
		return "", err
	}
	if value == nil || value.IsNil() {
		return "", nil
	}
	return value.String(), nil
}

// GetEpochKey 登录世代缓存key
func GetEpochKey(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenEpoch, appName, userId)
}

// Logout 注销登录
func Logout(r *ghttp.Request) (err error) {
	var (
		ctx    = r.Context()
		header = GetAuthorization(r)
	)

	if header == "" {
		err = errorLogin
		return
	}

	claims, err := parseToken(ctx, header)
	if err != nil {
		g.Log().Debugf(ctx, "logout parseToken err:%+v", err)
		err = errorLogin
		return
	}

	var (
		// 认证key。登录时按用户 App 写入，登出必须用同一标识
		authKey  = GetAuthKey(header)
		tokenKey = GetTokenKey(claims.App, authKey)
		bindKey  = GetBindKey(claims.App, claims.Id)
	)

	// 与续期协程共用一把锁，避免注销后旧令牌被异步续期写回
	lock := lockRefresh(claims.App, claims.Id)
	lock.Lock()
	defer lock.Unlock()

	// 删除token
	if _, err = cache.Instance().Remove(ctx, tokenKey); err != nil {
		return
	}
	// 多端登录只移除当前会话，单端登录移除身份绑定
	// 当前已持有该用户锁，必须调用 Unsafe 版本，否则会自锁死
	_ = removeSessionUnsafe(ctx, claims.App, claims.Id, header)
	if cfg := currentConfig(); cfg == nil || !cfg.MultiLogin {
		if _, err = cache.Instance().Remove(ctx, bindKey); err != nil {
			return
		}
	}
	return
}

// ParseLoginUser 解析登录用户信息
func ParseLoginUser(r *ghttp.Request) (user *model.Identity, err error) {
	claims, tk, tokenKey, err := parseLoginUser(r)
	if err != nil {
		return nil, err
	}

	var (
		ctx     = r.Context()
		now     = gtime.Now()
		bindKey = GetBindKey(claims.App, claims.Id)
	)

	// 自动刷新token有效期
	refreshToken := func() {
		cfg := currentConfig()
		if cfg == nil {
			return
		}
		// 未开启自动刷新
		if !cfg.AutoRefresh {
			return
		}

		// 刷新次数已达上限
		if cfg.MaxRefreshTimes != -1 && tk.RefreshCount >= cfg.MaxRefreshTimes {
			return
		}

		// 未达到刷新间隔
		if gtime.New(tk.RefreshAt).Unix()+cfg.RefreshInterval > now.Unix() {
			return
		}

		// 与注销共用一把锁；锁内重新读取当前令牌，确认仍是本次请求解析到的那一枚
		lock := lockRefresh(claims.App, claims.Id)
		lock.Lock()
		defer lock.Unlock()

		duration := time.Second * gconv.Duration(cfg.Expires)
		current, getErr := cache.Instance().Get(ctx, tokenKey)
		if getErr != nil {
			g.Log().Warningf(ctx, "token 续期前读取失败 err:%+v", getErr)
			return
		}
		if current.IsNil() || current.IsEmpty() {
			return
		}
		var latest Token
		if scanErr := current.Scan(&latest); scanErr != nil || latest.Version != tk.Version {
			return
		}

		if !cfg.MultiLogin {
			origin, bindErr := cache.Instance().Get(ctx, bindKey)
			if bindErr != nil || origin == nil || origin.IsEmpty() || origin.String() != tokenKey {
				// 已经被其他登录顶掉或已注销，不再续期，更不能把绑定抢回来
				return
			}
		}

		// 刷新有效期
		latest.ExpireAt = now.Unix() + cfg.Expires
		latest.RefreshAt = now.Unix()
		latest.RefreshCount += 1

		if setErr := cache.Instance().Set(ctx, tokenKey, &latest, duration); setErr != nil {
			g.Log().Warningf(ctx, "token 续期失败 err:%+v", setErr)
			return
		}

		if setErr := cache.Instance().Set(ctx, bindKey, tokenKey, duration); setErr != nil {
			g.Log().Warningf(ctx, "token 续期失败 err:%+v", setErr)
			return
		}
	}

	simple.SafeGo(ctx, func(ctx context.Context) {
		refreshToken()
	})

	user = claims.Identity
	return
}

// PeekLoginUser 解析登录用户信息但不续期；解锁校验不能顺带续期，单端登录下会与新签的 token 竞争
func PeekLoginUser(r *ghttp.Request) (*model.Identity, error) {
	claims, _, _, err := parseLoginUser(r)
	if err != nil {
		return nil, err
	}
	return claims.Identity, nil
}

func parseLoginUser(r *ghttp.Request) (claims *Claims, tk *Token, tokenKey string, err error) {
	var (
		ctx    = r.Context()
		header = GetAuthorization(r)
	)

	if header == "" {
		err = errorLogin
		return
	}

	claims, err = parseToken(ctx, header)
	if err != nil {
		g.Log().Debugf(ctx, "parseToken err:%+v", err)
		err = errorLogin
		return
	}

	var (
		// 认证key
		authKey = GetAuthKey(header)
		// 身份绑定
		bindKey = GetBindKey(claims.App, claims.Id)
	)
	tokenKey = GetTokenKey(claims.App, authKey)

	// 检查token是否存在
	tkVal, err := cache.Instance().Get(ctx, tokenKey)
	if err != nil {
		g.Log().Debugf(ctx, "get tokenKey err:%+v", err)
		err = errorLogin
		return
	}

	if tkVal.IsEmpty() {
		g.Log().Debug(ctx, "token isEmpty")
		err = errorLogin
		return
	}

	if err = tkVal.Scan(&tk); err != nil {
		g.Log().Debugf(ctx, "token scan err:%+v", err)
		err = errorLogin
		return
	}

	if tk == nil {
		g.Log().Debugf(ctx, "token = nil")
		err = errorLogin
		return
	}

	if tk.ExpireAt < gtime.Now().Unix() {
		g.Log().Debugf(ctx, "token expired.")
		err = errorLogin
		return
	}

	// 登录世代不符说明该用户改过密码或被禁用，令牌立即失效
	epoch, epochErr := currentEpoch(ctx, claims.App, claims.Id)
	if epochErr != nil {
		g.Log().Warningf(ctx, "读取登录世代失败 err:%+v", epochErr)
		err = errorLogin
		return
	}
	if tk.Epoch != epoch {
		g.Log().Debugf(ctx, "token epoch mismatch, want:%v got:%v", epoch, tk.Epoch)
		err = errorLogin
		return
	}

	// 是否允许多端登录
	if cfg := currentConfig(); cfg == nil || !cfg.MultiLogin {
		origin, err := cache.Instance().Get(ctx, bindKey)
		if err != nil {
			g.Log().Debugf(ctx, "bindKey get err:%+v", err)
			return nil, nil, "", errorLogin
		}

		if origin == nil || origin.IsEmpty() {
			g.Log().Debug(ctx, "bindKey isEmpty")
			return nil, nil, "", errorLogin
		}

		if tokenKey != origin.String() {
			g.Log().Debugf(ctx, "bindKey offsite login tokenKey:%v, origin:%v", tokenKey, origin.String())
			return nil, nil, "", errorMultiLogin
		}
	}
	return
}

// parseToken 解析jwt令牌
func parseToken(ctx context.Context, header string) (*Claims, error) {
	cfg := currentConfig()
	if cfg == nil {
		return nil, errorLogin
	}
	token, err := jwt.ParseWithClaims(header, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(cfg.SecretKey), nil
	})

	if err != nil {
		g.Log().Debugf(ctx, "parseToken err:%+v", err)
		return nil, err
	}

	if !token.Valid {
		return nil, errorLogin
	}

	claims, ok := token.Claims.(*Claims)
	if !ok {
		return nil, errorLogin
	}
	return claims, nil
}

// GetAuthorization 获取authorization
func GetAuthorization(r *ghttp.Request) string {
	// 默认从请求头获取
	var authorization = r.Header.Get("Authorization")

	// 如果请求头不存在则从get参数获取
	if authorization == "" {
		return r.Get("authorization").String()
	}
	return strings.TrimPrefix(authorization, "Bearer ")
}

// GetAuthKey 认证key
func GetAuthKey(token string) string {
	return gmd5.MustEncryptString("hotgo" + token)
}

// GetTokenKey 令牌缓存key
func GetTokenKey(appName, authKey string) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheToken, appName, authKey)
}

// GetBindKey 令牌身份绑定key
func GetBindKey(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenBind, appName, userId)
}

// GetSessionKey 多端登录会话列表key
func GetSessionKey(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenSession, appName, userId)
}

// sessionRecord 会话列表中的一项
type sessionRecord struct {
	Token     string `json:"token"`
	LoginAt   int64  `json:"loginAt"`
	ExpireAt  int64  `json:"expireAt"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
}

// addSession 把本次登录写入会话列表；同一用户会话过多时清理已过期的记录
func addSession(ctx context.Context, app string, userId int64, token string, value *Token, duration time.Duration) error {
	lock := lockRefresh(app, userId)
	lock.Lock()
	defer lock.Unlock()

	records, err := listSessionsUnsafe(ctx, app, userId)
	if err != nil {
		return err
	}
	now := gtime.Now().Unix()
	next := make([]*sessionRecord, 0, len(records)+1)
	for _, r := range records {
		if r.ExpireAt > now {
			next = append(next, r)
		}
	}
	next = append(next, &sessionRecord{
		Token:     token,
		LoginAt:   value.LoginAt,
		ExpireAt:  value.ExpireAt,
		IP:        value.IP,
		UserAgent: value.UserAgent,
	})
	return cache.Instance().Set(ctx, GetSessionKey(app, userId), next, duration)
}

// removeSession 从会话列表移除指定令牌
func removeSession(ctx context.Context, app string, userId int64, token string) error {
	lock := lockRefresh(app, userId)
	lock.Lock()
	defer lock.Unlock()
	return removeSessionUnsafe(ctx, app, userId, token)
}

// removeSessionUnsafe 移除指定令牌，调用方需持有该用户锁
func removeSessionUnsafe(ctx context.Context, app string, userId int64, token string) error {
	records, err := listSessionsUnsafe(ctx, app, userId)
	if err != nil {
		return err
	}
	now := gtime.Now().Unix()
	next := make([]*sessionRecord, 0, len(records))
	for _, r := range records {
		if r.ExpireAt > now && r.Token != token {
			next = append(next, r)
		}
	}
	if len(next) == 0 {
		_, err = cache.Instance().Remove(ctx, GetSessionKey(app, userId))
		return err
	}
	cfg := currentConfig()
	expires := int64(86400)
	if cfg != nil && cfg.Expires > 0 {
		expires = cfg.Expires
	}
	return cache.Instance().Set(ctx, GetSessionKey(app, userId), next, time.Second*gconv.Duration(expires))
}

func clearSessions(ctx context.Context, app string, userId int64) error {
	_, err := cache.Instance().Remove(ctx, GetSessionKey(app, userId))
	return err
}

// listSessionsUnsafe 读取会话列表，调用方需自行保证并发安全
func listSessionsUnsafe(ctx context.Context, app string, userId int64) ([]*sessionRecord, error) {
	value, err := cache.Instance().Get(ctx, GetSessionKey(app, userId))
	if err != nil || value == nil || value.IsNil() || value.IsEmpty() {
		return nil, err
	}
	var records []*sessionRecord
	if err = value.Scan(&records); err != nil {
		return nil, err
	}
	return records, nil
}

// ListSessions 列出指定用户的有效登录设备，currentToken 用于标记当前设备
func ListSessions(ctx context.Context, app string, userId int64, currentToken string) ([]*SessionInfo, error) {
	records, err := listSessionsUnsafe(ctx, app, userId)
	if err != nil {
		return nil, err
	}
	now := gtime.Now().Unix()
	list := make([]*SessionInfo, 0, len(records))
	for _, r := range records {
		if r.ExpireAt <= now {
			continue
		}
		// 会话对应令牌必须仍然存在，否则视为已失效
		exist, err := cache.Instance().Contains(ctx, GetTokenKey(app, GetAuthKey(r.Token)))
		if err != nil {
			return nil, err
		}
		if !exist {
			continue
		}
		list = append(list, &SessionInfo{
			Token:     r.Token,
			LoginAt:   r.LoginAt,
			ExpireAt:  r.ExpireAt,
			IP:        r.IP,
			UserAgent: r.UserAgent,
			Current:   r.Token == currentToken,
		})
	}
	return list, nil
}

// KickSession 踢掉指定会话，仅能操作属于该用户的会话
func KickSession(ctx context.Context, app string, userId int64, token, currentToken string) error {
	lock := lockRefresh(app, userId)
	lock.Lock()
	defer lock.Unlock()

	records, err := listSessionsUnsafe(ctx, app, userId)
	if err != nil {
		return err
	}
	found := false
	for _, r := range records {
		if r.Token == token {
			found = true
			break
		}
	}
	if !found {
		return gerror.New("会话不存在或已被注销")
	}
	if _, err = cache.Instance().Remove(ctx, GetTokenKey(app, GetAuthKey(token))); err != nil {
		return err
	}
	// 剔除后重写会话列表；被踢的是当前会话时一并移除身份绑定
	if err = removeSessionUnsafe(ctx, app, userId, token); err != nil {
		return err
	}
	if token == currentToken {
		_, err = cache.Instance().Remove(ctx, GetBindKey(app, userId))
	}
	return err
}
