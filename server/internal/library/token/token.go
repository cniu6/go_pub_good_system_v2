// Package token
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package token

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/crypto/gmd5"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gconv"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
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
	ExpireAt     int64  `json:"exp"`  // token过期时间
	HardExpireAt int64  `json:"hexp"` // 签名令牌允许的最长寿命；0 为兼容旧令牌或不限制续期
	RefreshAt    int64  `json:"ra"`   // 刷新时间
	RefreshCount int64  `json:"rc"`   // 刷新次数
	Version      int64  `json:"ver"`  // 登录实例标识，防止续期覆盖其他登录
	Epoch        string `json:"ep"`   // 用户登录世代，改密/禁用时变化
	GlobalEpoch  string `json:"gep"`  // 全局登录世代，切换单/多端模式时变化
	SessionId    string `json:"sid"`  // 不可用于登录的会话标识
	LoginAt      int64  `json:"la"`   // 本次登录时间
	IP           string `json:"ip"`   // 本次登录IP
	UserAgent    string `json:"ua"`   // 本次登录设备信息
}

// SessionInfo 会话列表项，供当前用户查看并踢掉指定设备。
// 只暴露不可用于登录的 SessionId，绝不向一个设备返回其它设备的 JWT。
type SessionInfo struct {
	SessionId    string `json:"sessionId"` // 会话标识
	LoginAt      int64  `json:"loginAt"`   // 登录时间
	ExpireAt     int64  `json:"expireAt"`  // 过期时间
	IP           string `json:"ip"`        // 登录IP
	UserAgent    string `json:"userAgent"` // 设备信息
	Current      bool   `json:"current"`   // 是否为当前会话
	RefreshCount int64  `json:"refreshCount"`
}

var (
	config     *model.TokenConfig
	configMu   sync.RWMutex
	errorLogin = gerror.New("登录身份已失效，请重新登录！")
	// errorUnavailable 表示缓存/会话存储暂时不可用，调用方据此返回可重试错误而不是把连接全部登出。
	errorUnavailable = gerror.NewCode(gcode.CodeServerBusy, "登录校验服务暂时不可用，请稍后重试")
	// 固定数量分片锁，避免为每个登录用户永久保留一把锁。
	refreshLocks [256]sync.Mutex
)

// lockRefresh 串行化本进程的同账号续期；跨实例撤销由共享世代与撤销墓碑保证。
func lockRefresh(app string, userId int64) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(fmt.Sprintf("%s:%d", app, userId)))
	return &refreshLocks[hash.Sum32()%uint32(len(refreshLocks))]
}

// SetConfig 替换令牌配置。后台切换登录模式时会并发调用，必须加锁保护。
func SetConfig(c *model.TokenConfig) {
	configMu.Lock()
	defer configMu.Unlock()
	if c == nil {
		config = nil
		return
	}
	copied := *c
	config = &copied
}

// currentConfig 读取令牌配置快照，避免调用方修改共享指针或并发读到不一致状态。
func currentConfig() *model.TokenConfig {
	configMu.RLock()
	defer configMu.RUnlock()
	if config == nil {
		return nil
	}
	copied := *config
	return &copied
}

func GetConfig() *model.TokenConfig {
	return currentConfig()
}

// maxTokenLifetime 包括初始有效期及全部允许的续期，0 表示不限制续期寿命。
func maxTokenLifetime(cfg *model.TokenConfig) (time.Duration, error) {
	const maxSeconds = int64(math.MaxInt64 / int64(time.Second))
	if cfg.Expires <= 0 || cfg.Expires > maxSeconds || cfg.MaxRefreshTimes < -1 || cfg.RefreshInterval < 0 {
		return 0, gerror.New("登录有效期或续期配置不合法")
	}
	if cfg.AutoRefresh && cfg.MaxRefreshTimes == -1 {
		return 0, nil
	}
	periods := int64(1)
	if cfg.AutoRefresh {
		if cfg.MaxRefreshTimes >= maxSeconds/cfg.Expires {
			return 0, gerror.New("登录令牌最长有效期超出支持范围")
		}
		periods += cfg.MaxRefreshTimes
	}
	return time.Duration(periods*cfg.Expires) * time.Second, nil
}

// Login 登录
func Login(ctx context.Context, user *model.Identity, meta ...*LoginMeta) (string, int64, error) {
	cfg := currentConfig()
	if cfg == nil {
		return "", 0, gerror.New("登录配置未初始化")
	}
	if user == nil || user.Id <= 0 || user.App == "" || cfg.SecretKey == "" {
		return "", 0, gerror.New("登录身份或签名配置不完整")
	}
	lifetime, err := maxTokenLifetime(cfg)
	if err != nil {
		return "", 0, err
	}

	// 唯一 ID 区分设备，签名中的绝对过期时间限定所有续期可能达到的最长寿命。
	issuedAt := time.Now()
	registered := jwt.RegisteredClaims{ID: rand.Text(), IssuedAt: jwt.NewNumericDate(issuedAt)}
	if lifetime > 0 {
		registered.ExpiresAt = jwt.NewNumericDate(issuedAt.Add(lifetime))
	}
	claims := Claims{user, registered}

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
	)
	duration := time.Second * gconv.Duration(cfg.Expires)

	lock := lockRefresh(user.App, user.Id)
	lock.Lock()
	defer lock.Unlock()

	// 单端登录先准备新世代，待令牌与设备索引均写入后再发布。
	// 准备阶段失败不影响已有会话，也绝不通过恢复旧世代来回滚撤销。
	var epoch string
	if cfg.MultiLogin {
		epoch, err = currentEpoch(ctx, user.App, user.Id)
	} else {
		epoch = rand.Text()
	}
	if err != nil {
		return "", 0, err
	}
	globalEpoch, err := currentGlobalEpoch(ctx, user.App)
	if err != nil {
		return "", 0, err
	}

	token := &Token{
		ExpireAt:     now.Unix() + cfg.Expires,
		RefreshAt:    now.Unix(),
		RefreshCount: 0,
		Version:      now.UnixNano(),
		Epoch:        epoch,
		GlobalEpoch:  globalEpoch,
		SessionId:    claims.ID,
		LoginAt:      now.Unix(),
	}
	if claims.ExpiresAt != nil {
		token.HardExpireAt = claims.ExpiresAt.Unix()
	}
	if len(meta) > 0 && meta[0] != nil {
		token.IP = meta[0].IP
		token.UserAgent = meta[0].UserAgent
	}

	if err = cache.Instance().Set(ctx, tokenKey, token, duration); err != nil {
		_, _ = cache.Instance().Remove(ctx, tokenKey)
		return "", 0, err
	}

	// 单端和多端都记录当前设备。单端旧会话由世代失效，不能全量删除索引，
	// 否则并发新登录可能被另一个实例的清理操作误删。
	sessionKey := GetSessionKey(user.App, user.Id, token.SessionId)
	if err = addSession(ctx, user.App, user.Id, token, authKey, duration); err != nil {
		_, _ = cache.Instance().Remove(ctx, tokenKey, sessionKey)
		return "", 0, gerror.Wrap(err, "记录登录会话失败")
	}
	if !cfg.MultiLogin {
		if err = cache.Instance().Set(ctx, GetEpochKey(user.App, user.Id), epoch, 0); err != nil {
			_, _ = cache.Instance().Remove(ctx, tokenKey, sessionKey)
			return "", 0, gerror.Wrap(err, "启用登录会话失败")
		}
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
	epoch := rand.Text()
	if err := cache.Instance().Set(ctx, GetEpochKey(app, userId), epoch, 0); err != nil {
		return err
	}

	sessions, listErr := listSessionRecords(ctx, app, userId)
	if listErr != nil {
		g.Log().Warningf(ctx, "切换用户登录世代后扫描旧会话失败 uid:%v err:%+v", userId, listErr)
	}
	keys := make([]any, 0, len(sessions)*2+2)
	for _, session := range sessions {
		key := GetTokenKey(app, session.AuthKey)
		value, getErr := cache.Instance().Get(ctx, key)
		if getErr != nil {
			continue
		}
		var stored Token
		if value != nil && !value.IsNil() && value.Scan(&stored) == nil && stored.Epoch == epoch {
			// 撤销完成后新登录的会话属于新世代，不得被旧会话清理误删。
			continue
		}
		keys = append(keys, key, GetSessionKey(app, userId, session.SessionId))
	}
	keys = append(keys, GetBindKey(app, userId), GetLegacySessionKey(app, userId))
	if _, removeErr := cache.Instance().Remove(ctx, keys...); removeErr != nil {
		// 世代已经切换，旧令牌即使物理残留也无法通过校验；清理失败只记录告警，不回滚业务操作。
		g.Log().Warningf(ctx, "用户旧会话物理清理失败 uid:%v err:%+v", userId, removeErr)
	}
	return nil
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

// GetEpochKey 用户登录世代缓存key
func GetEpochKey(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenEpoch, appName, userId)
}

// GetGlobalEpochKey 全局登录世代缓存key；切换单端/多端模式时变化
func GetGlobalEpochKey(appName string) string {
	return fmt.Sprintf("%v:%v", consts.CacheTokenGlobalEpoch, appName)
}

// currentGlobalEpoch 读取应用级全局登录世代
func currentGlobalEpoch(ctx context.Context, app string) (string, error) {
	value, err := cache.Instance().Get(ctx, GetGlobalEpochKey(app))
	if err != nil || value == nil || value.IsNil() {
		return "", err
	}
	return value.String(), nil
}

// RevokeAll 切换全局登录世代，使该应用全部旧令牌立即失效。
// 用于切换单端/多端模式等需要统一重登的安全配置变化。
func RevokeAll(ctx context.Context, app string) error {
	// 与 config 包 newPolicyEpoch 格式一致：时间前缀 + 随机后缀，保证单调。
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	epoch := fmt.Sprintf("%016x-%s", uint64(time.Now().UnixNano()), hex.EncodeToString(buf))
	return ApplyGlobalEpoch(ctx, app, epoch)
}

// ApplyGlobalEpoch 发布目标世代；重复发布同一世代幂等，旧世代不能回退新世代。
// 单调性通过 epoch 中编码的时间戳实现：新世代始终“大于”旧世代，
// 并发发布时用一次性锁串行化读改写，缓存异常时返回错误让调用方保留补偿记录。
func ApplyGlobalEpoch(ctx context.Context, app, epoch string) error {
	if app == "" || epoch == "" {
		return gerror.New("登录世代参数不完整")
	}
	// 一次性锁只保护本次读改写窗口；用唯一值标识持有者，释放前确认仍是自己持有，
	// 避免 TTL 到期后误删其他实例刚持有的锁。
	lockKey := GetGlobalEpochGuardKey(app)
	owner := rand.Text()
	for i := 0; i < 100; i++ {
		ok, err := cache.Instance().SetIfNotExist(ctx, lockKey, owner, globalEpochLockTTL)
		if err != nil {
			return err
		}
		if ok {
			defer func() {
				if value, e := cache.Instance().Get(ctx, lockKey); e == nil && value != nil && value.String() == owner {
					_, _ = cache.Instance().Remove(ctx, lockKey)
				}
			}()
			current, err := currentGlobalEpoch(ctx, app)
			if err != nil {
				return err
			}
			if current == epoch {
				return nil
			}
			if current != "" && epochSortKey(epoch) <= epochSortKey(current) {
				return gerror.New("旧任务不能覆盖较新的登录世代")
			}
			return cache.Instance().Set(ctx, GetGlobalEpochKey(app), epoch, 0)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return gerror.New("获取登录世代发布锁超时")
}

// epochSortKey 返回世代的单调排序键。
// 新世代格式为 “16位十六进制UnixNano-随机”；旧部署可能只有随机串，
// 统一映射到空串，保证任意新世代都能覆盖旧世代（兼容迁移不阻塞换代）。
func epochSortKey(epoch string) string {
	if len(epoch) > 20 && epoch[16] == '-' {
		return epoch[:16]
	}
	return ""
}

// GetGlobalEpochGuardKey 全局世代发布锁，只保护单次读改写窗口。
func GetGlobalEpochGuardKey(appName string) string {
	return fmt.Sprintf("%v:%v", consts.CacheTokenGlobalEpochGuard, appName)
}

const globalEpochLockTTL = 500 * time.Millisecond

// GlobalEpochMatches 比对缓存中的有效世代与期望值。
// 缓存异常一律返回 false，调用方据此 fail closed，不放宽令牌校验。
func GlobalEpochMatches(ctx context.Context, app, epoch string) bool {
	if app == "" || epoch == "" {
		return false
	}
	current, err := currentGlobalEpoch(ctx, app)
	return err == nil && current == epoch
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
	return RevokeSession(ctx, claims, header)
}

// RevokeSession 撤销指定会话的令牌；后台强制下线复用同一套墓碑、删除和会话清理逻辑。
func RevokeSession(ctx context.Context, claims *Claims, header string) (err error) {
	if claims == nil || claims.App == "" || claims.Id <= 0 || header == "" {
		return errorLogin
	}
	authKey := GetAuthKey(header)
	tokenKey := GetTokenKey(claims.App, authKey)
	bindKey := GetBindKey(claims.App, claims.Id) // 兼容清理旧版绑定键

	// 与续期协程共用一把锁，避免注销后旧令牌被异步续期写回
	lock := lockRefresh(claims.App, claims.Id)
	lock.Lock()
	defer lock.Unlock()

	// 先写跨实例撤销墓碑，再删除 token，避免别的实例并发续期把已注销令牌写回来
	absoluteExpiry := int64(0)
	if claims.ExpiresAt != nil {
		absoluteExpiry = claims.ExpiresAt.Unix()
	}
	if err = markRevoked(ctx, claims.App, authKey, absoluteExpiry); err != nil {
		return
	}
	if _, err = cache.Instance().Remove(ctx, tokenKey); err != nil {
		return
	}
	// 多端登录移除当前设备会话；单端登录移除身份绑定
	if err = removeSessionById(ctx, claims.App, claims.Id, claims.ID); err != nil {
		return
	}
	if cfg := currentConfig(); cfg == nil || !cfg.MultiLogin {
		if _, err = cache.Instance().Remove(ctx, bindKey); err != nil {
			return
		}
	}
	return
}

// RevokeAuthorization 解析原始令牌并撤销；用于持有建连凭据的在线连接强制下线。
func RevokeAuthorization(ctx context.Context, header string) error {
	if header == "" {
		return errorLogin
	}
	claims, err := parseToken(ctx, header)
	if err != nil {
		return errorLogin
	}
	return RevokeSession(ctx, claims, header)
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
		header  = GetAuthorization(r)
		authKey = GetAuthKey(header)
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
		if revoked, revokeErr := isRevoked(ctx, claims.App, authKey); revokeErr != nil || revoked {
			return
		}
		current, getErr := cache.Instance().Get(ctx, tokenKey)
		if getErr != nil {
			g.Log().Warningf(ctx, "token 续期前读取失败 err:%+v", getErr)
			return
		}
		if current == nil || current.IsNil() || current.IsEmpty() {
			return
		}
		var latest Token
		if scanErr := current.Scan(&latest); scanErr != nil || latest.Version != tk.Version {
			return
		}

		// 刷新有效期前重新确认用户/全局世代仍然匹配，防止改密或模式切换后旧协程把令牌续回来。
		userEpoch, userEpochErr := currentEpoch(ctx, claims.App, claims.Id)
		globalEpoch, globalEpochErr := currentGlobalEpoch(ctx, claims.App)
		if userEpochErr != nil || globalEpochErr != nil || latest.Epoch != userEpoch || latest.GlobalEpoch != globalEpoch {
			return
		}

		if latest.ExpireAt <= now.Unix() ||
			(cfg.MaxRefreshTimes != -1 && latest.RefreshCount >= cfg.MaxRefreshTimes) ||
			latest.RefreshAt+cfg.RefreshInterval > now.Unix() {
			return
		}
		latest.SessionId = claims.ID
		latest.HardExpireAt = tk.HardExpireAt
		latest.ExpireAt = now.Unix() + cfg.Expires
		if claims.ExpiresAt != nil && latest.ExpireAt > claims.ExpiresAt.Unix() {
			latest.ExpireAt = claims.ExpiresAt.Unix()
		}
		duration = time.Until(time.Unix(latest.ExpireAt, 0))
		if duration <= 0 {
			return
		}
		latest.RefreshAt = now.Unix()
		latest.RefreshCount++

		if setErr := cache.Instance().Set(ctx, tokenKey, &latest, duration); setErr != nil {
			g.Log().Warningf(ctx, "token 续期失败 err:%+v", setErr)
			return
		}
		if latest.SessionId != "" {
			if setErr := addSession(ctx, claims.App, claims.Id, &latest, authKey, duration); setErr != nil {
				g.Log().Warningf(ctx, "续期登录设备信息失败 err:%+v", setErr)
			}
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

	return parseCachedCredentials(ctx, claims, header)
}

// parseCachedCredentials 一次批量读取令牌、撤销墓碑、用户世代与全局世代，校验缓存侧状态。
func parseCachedCredentials(ctx context.Context, claims *Claims, header string) (resultClaims *Claims, tk *Token, tokenKey string, err error) {
	authKey := GetAuthKey(header)
	tokenKey = GetTokenKey(claims.App, authKey)
	revokedKey := GetRevokedKey(claims.App, authKey)
	userEpochKey := GetEpochKey(claims.App, claims.Id)
	globalEpochKey := GetGlobalEpochKey(claims.App)

	// 一次批量读取令牌、撤销墓碑、用户世代与全局世代，减少每条请求的缓存往返；
	// 读取失败属于基础设施暂不可用，返回可重试错误而不是把用户当作已退出登录。
	values, readErr := cache.GetMany(ctx, []string{revokedKey, tokenKey, userEpochKey, globalEpochKey})
	if readErr != nil {
		g.Log().Warningf(ctx, "读取令牌校验数据失败 err:%+v", readErr)
		err = errorUnavailable
		return
	}

	// 检查是否已撤销
	if revoked := values[revokedKey]; revoked != nil && !revoked.IsNil() && !revoked.IsEmpty() {
		err = errorLogin
		return
	}
	tkVal := values[tokenKey]
	if tkVal == nil || tkVal.IsNil() || tkVal.IsEmpty() {
		g.Log().Debug(ctx, "token isEmpty")
		err = errorLogin
		return
	}

	// 内存适配器可能返回缓存中的同一个 *Token；解码到独立结构体，
	// 避免只读校验补齐兼容字段时改写共享对象。
	var snapshot Token
	if err = tkVal.Scan(&snapshot); err != nil {
		g.Log().Debugf(ctx, "token scan err:%+v", err)
		err = errorLogin
		return
	}
	tk = &snapshot

	if tk.ExpireAt <= gtime.Now().Unix() {
		g.Log().Debugf(ctx, "token expired.")
		err = errorLogin
		return
	}
	// 兼容旧格式缓存：会话标识从已验签的 jti 获取，续期时随令牌一起补齐。
	if tk.SessionId == "" {
		tk.SessionId = claims.ID
	}
	if claims.ExpiresAt != nil {
		tk.HardExpireAt = claims.ExpiresAt.Unix()
	}

	// 登录世代不符说明该用户改过密码或被禁用，令牌立即失效
	epoch := ""
	if value := values[userEpochKey]; value != nil && !value.IsNil() {
		epoch = value.String()
	}
	if tk.Epoch != epoch {
		g.Log().Debugf(ctx, "token epoch mismatch, want:%v got:%v", epoch, tk.Epoch)
		err = errorLogin
		return
	}
	globalEpoch := ""
	if value := values[globalEpochKey]; value != nil && !value.IsNil() {
		globalEpoch = value.String()
	}
	if tk.GlobalEpoch != globalEpoch {
		g.Log().Debugf(ctx, "token global epoch mismatch, want:%v got:%v", globalEpoch, tk.GlobalEpoch)
		err = errorLogin
		return
	}

	// 单端/多端语义均由用户 epoch + 全局 epoch 保证，不再依赖单实例 bindKey，
	// 从而避免两个实例并发登录时互相覆盖 bindKey 导致新令牌被误拒。
	resultClaims = claims
	return
}

// ValidateRawCredentials 仅校验原始令牌当前是否有效（不续期、不依赖 HTTP 请求），
// 供 WebSocket 等高频调用方在批量读取后复用同一套世代与撤销判断。
func ValidateRawCredentials(ctx context.Context, header string, user *model.Identity) error {
	if header == "" || user == nil || user.App == "" || user.Id <= 0 {
		return errorLogin
	}
	var validateErr error
	_, _, _, validateErr = parseRawCredentials(ctx, user.App, user.Id, header)
	return validateErr
}

// parseRawCredentials 与 parseLoginUser 使用同一批批量读取与判定规则，供非 HTTP 场景调用。
func parseRawCredentials(ctx context.Context, app string, userId int64, header string) (claims *Claims, tk *Token, tokenKey string, err error) {
	claims, err = parseToken(ctx, header)
	if err != nil {
		return nil, nil, "", errorLogin
	}
	if claims.App != app || claims.Id != userId {
		return nil, nil, "", errorLogin
	}
	return parseCachedCredentials(ctx, claims, header)
}

// parseToken 解析jwt令牌
func parseToken(ctx context.Context, header string) (*Claims, error) {
	cfg := currentConfig()
	if cfg == nil {
		return nil, errorLogin
	}
	token, err := jwt.ParseWithClaims(header, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(cfg.SecretKey), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))

	if err != nil {
		g.Log().Debugf(ctx, "parseToken err:%+v", err)
		return nil, err
	}

	if !token.Valid {
		return nil, errorLogin
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || claims.Identity == nil || claims.Id <= 0 || claims.App == "" {
		return nil, errorLogin
	}
	return claims, nil
}

const (
	WebSocketProtocol   = "hotgo"
	WebSocketAuthPrefix = "hotgo-auth."
)

// GetAuthorization 只从请求头读取凭据，不接受 URL 或表单中的登录令牌。
// 浏览器 WebSocket 无法自定义 Authorization，改用不回显的子协议凭据。
func GetAuthorization(r *ghttp.Request) string {
	if r == nil || r.Request == nil {
		return ""
	}
	if authorization := r.Header.Get("Authorization"); authorization != "" {
		return strings.TrimPrefix(authorization, "Bearer ")
	}
	if !websocket.IsWebSocketUpgrade(r.Request) {
		return ""
	}
	var authorization string
	for _, protocol := range websocket.Subprotocols(r.Request) {
		if strings.HasPrefix(protocol, WebSocketAuthPrefix) {
			if authorization != "" {
				return ""
			}
			authorization = strings.TrimPrefix(protocol, WebSocketAuthPrefix)
		}
	}
	return authorization
}

// GetAuthKey 认证key
func GetAuthKey(token string) string {
	return gmd5.MustEncryptString("hotgo" + token)
}

// GetTokenKey 令牌缓存key
func GetTokenKey(appName, authKey string) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheToken, appName, authKey)
}

// GetRevokedKey 单会话撤销墓碑key；跨实例阻止注销后并发续期把令牌复活
func GetRevokedKey(appName, authKey string) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenRevoked, appName, authKey)
}

func markRevoked(ctx context.Context, app, authKey string, absoluteExpiry int64) error {
	// 墓碑必须覆盖所有在途续期可能达到的寿命。旧令牌和无限续期没有签名寿命上限，
	// 不能提前删除墓碑，否则迟到的写入会重新获得访问权限。
	duration := time.Duration(0)
	if absoluteExpiry > 0 {
		duration = time.Until(time.Unix(absoluteExpiry, 0)) + time.Second
		if duration <= 0 {
			duration = time.Second
		}
	}
	return cache.Instance().Set(ctx, GetRevokedKey(app, authKey), 1, duration)
}

func isRevoked(ctx context.Context, app, authKey string) (bool, error) {
	return cache.Instance().Contains(ctx, GetRevokedKey(app, authKey))
}

// GetBindKey 令牌身份绑定key
func GetBindKey(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v", consts.CacheTokenBind, appName, userId)
}

// GetSessionPrefix 当前用户所有设备会话的缓存前缀
func GetSessionPrefix(appName string, userId int64) string {
	return fmt.Sprintf("%v:%v:%v:", consts.CacheTokenSession, appName, userId)
}

// GetSessionKey 会话缓存key。不给 sessionId 时返回旧版数组key，传入时返回单设备key。
func GetSessionKey(appName string, userId int64, sessionId ...string) string {
	if len(sessionId) == 0 || sessionId[0] == "" {
		return fmt.Sprintf("%v:%v:%v", consts.CacheTokenSession, appName, userId)
	}
	return GetSessionPrefix(appName, userId) + sessionId[0]
}

// GetLegacySessionKey 旧版把全部设备存为一个数组，读取时自动升级
func GetLegacySessionKey(appName string, userId int64) string {
	return GetSessionKey(appName, userId)
}

type sessionRecord struct {
	SessionId string `json:"sessionId"`
	AuthKey   string `json:"authKey"` // 令牌哈希，只用于删除令牌，不能还原 JWT
	LoginAt   int64  `json:"loginAt"`
	ExpireAt  int64  `json:"expireAt"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
}

// legacySessionRecord 兼容旧版数组；Token 只在服务端缓存中读取，不再返回给客户端。
type legacySessionRecord struct {
	Token     string `json:"token"`
	LoginAt   int64  `json:"loginAt"`
	ExpireAt  int64  `json:"expireAt"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
}

// addSession 每个设备独立一个 key，跨实例并发登录不会读改写同一数组。
func addSession(ctx context.Context, app string, userId int64, value *Token, authKey string, duration time.Duration) error {
	if value == nil || value.SessionId == "" || authKey == "" {
		return gerror.New("登录会话信息不完整")
	}
	record := &sessionRecord{
		SessionId: value.SessionId,
		AuthKey:   authKey,
		LoginAt:   value.LoginAt,
		ExpireAt:  value.ExpireAt,
		IP:        value.IP,
		UserAgent: value.UserAgent,
	}
	return cache.Instance().Set(ctx, GetSessionKey(app, userId, value.SessionId), record, duration)
}

func removeSessionById(ctx context.Context, app string, userId int64, sessionId string) error {
	if sessionId == "" {
		return nil
	}
	_, err := cache.Instance().Remove(ctx, GetSessionKey(app, userId, sessionId))
	return err
}

// migrateLegacySessions 把旧数组缓存按设备拆成独立 key。
func migrateLegacySessions(ctx context.Context, app string, userId int64) error {
	key := GetLegacySessionKey(app, userId)
	value, err := cache.Instance().Get(ctx, key)
	if err != nil || value == nil || value.IsNil() || value.IsEmpty() {
		return err
	}
	var records []*legacySessionRecord
	if err = value.Scan(&records); err != nil {
		return err
	}
	now := gtime.Now().Unix()
	for _, old := range records {
		if old == nil || old.Token == "" || old.ExpireAt <= now {
			continue
		}
		claims, parseErr := parseToken(ctx, old.Token)
		if parseErr != nil || claims == nil || claims.ID == "" || claims.App != app || claims.Id != userId {
			continue
		}
		duration := time.Until(time.Unix(old.ExpireAt, 0))
		if duration <= 0 {
			continue
		}
		record := &sessionRecord{
			SessionId: claims.ID,
			AuthKey:   GetAuthKey(old.Token),
			LoginAt:   old.LoginAt,
			ExpireAt:  old.ExpireAt,
			IP:        old.IP,
			UserAgent: old.UserAgent,
		}
		if err = cache.Instance().Set(ctx, GetSessionKey(app, userId, claims.ID), record, duration); err != nil {
			return err
		}
	}
	_, err = cache.Instance().Remove(ctx, key)
	return err
}

func listSessionRecords(ctx context.Context, app string, userId int64) ([]*sessionRecord, error) {
	// 一次性兼容旧格式；并发调用最多重复写相同独立 key，不会丢数据。
	if err := migrateLegacySessions(ctx, app, userId); err != nil {
		return nil, err
	}
	keys, err := cache.KeysByPrefix(ctx, cache.Instance().GetAdapter(), cache.Mode(), GetSessionPrefix(app, userId))
	if err != nil {
		return nil, err
	}
	list := make([]*sessionRecord, 0, len(keys))
	for _, key := range keys {
		value, getErr := cache.Instance().Get(ctx, key)
		if getErr != nil {
			return nil, getErr
		}
		if value == nil || value.IsNil() || value.IsEmpty() {
			continue
		}
		record := new(sessionRecord)
		if scanErr := value.Scan(record); scanErr != nil || record.SessionId == "" || record.AuthKey == "" {
			continue
		}
		list = append(list, record)
	}
	return list, nil
}

// ListSessions 列出指定用户的有效登录设备；响应只含 sessionId，不泄露 JWT。
func ListSessions(ctx context.Context, app string, userId int64, currentToken string) ([]*SessionInfo, error) {
	records, err := listSessionRecords(ctx, app, userId)
	if err != nil {
		return nil, err
	}
	globalEpoch, err := currentGlobalEpoch(ctx, app)
	if err != nil {
		return nil, err
	}
	userEpoch, err := currentEpoch(ctx, app, userId)
	if err != nil {
		return nil, err
	}
	currentAuthKey := GetAuthKey(currentToken)
	now := gtime.Now().Unix()
	list := make([]*SessionInfo, 0, len(records))
	for _, r := range records {
		if r.ExpireAt <= now {
			continue
		}
		revoked, revokeErr := isRevoked(ctx, app, r.AuthKey)
		if revokeErr != nil {
			return nil, revokeErr
		}
		if revoked {
			continue
		}
		rawToken, getErr := cache.Instance().Get(ctx, GetTokenKey(app, r.AuthKey))
		if getErr != nil {
			return nil, getErr
		}
		if rawToken == nil || rawToken.IsNil() || rawToken.IsEmpty() {
			continue
		}
		stored := new(Token)
		if scanErr := rawToken.Scan(stored); scanErr != nil ||
			(stored.SessionId != "" && stored.SessionId != r.SessionId) || stored.ExpireAt <= now ||
			stored.GlobalEpoch != globalEpoch || stored.Epoch != userEpoch {
			// 列表只过滤失效会话，不凭过时快照删除并发登录/续期刚写入的数据。
			// 旧记录由缓存 TTL 和明确的撤销操作清理。
			continue
		}
		list = append(list, &SessionInfo{
			SessionId: r.SessionId,
			LoginAt:   r.LoginAt,
			ExpireAt:  r.ExpireAt,
			IP:        r.IP,
			UserAgent: r.UserAgent,
			Current:   r.AuthKey == currentAuthKey,
		})
	}
	return list, nil
}

// KickSession 踢掉指定设备。sessionId 无法用于登录，服务端从会话记录获取 token 哈希并删除令牌。
func KickSession(ctx context.Context, app string, userId int64, sessionId, currentToken string) error {
	if sessionId == "" {
		return gerror.New("会话标识不能为空")
	}
	if err := migrateLegacySessions(ctx, app, userId); err != nil {
		return err
	}
	key := GetSessionKey(app, userId, sessionId)
	value, err := cache.Instance().Get(ctx, key)
	if err != nil || value == nil || value.IsNil() || value.IsEmpty() {
		return gerror.New("会话不存在或已被注销")
	}
	record := new(sessionRecord)
	if err = value.Scan(record); err != nil || record.AuthKey == "" {
		return gerror.New("会话数据损坏，请重新登录")
	}
	tokenKey := GetTokenKey(app, record.AuthKey)
	rawToken, getErr := cache.Instance().Get(ctx, tokenKey)
	if getErr != nil {
		return getErr
	}
	var stored Token
	if rawToken != nil && !rawToken.IsNil() {
		_ = rawToken.Scan(&stored)
	}
	if err = markRevoked(ctx, app, record.AuthKey, stored.HardExpireAt); err != nil {
		return err
	}
	if _, err = cache.Instance().Remove(ctx, tokenKey, key); err != nil {
		return err
	}
	if record.AuthKey == GetAuthKey(currentToken) {
		_, err = cache.Instance().Remove(ctx, GetBindKey(app, userId))
	}
	return err
}

// ErrSessionUnavailable 表示登录校验存储暂时不可用（可重试）；调用方据此区别于凭据失效。
var ErrSessionUnavailable = errorUnavailable

// IsUnavailable 判断错误是否表示登录校验存储暂时不可用（可重试），而不是凭据失效。
func IsUnavailable(err error) bool {
	return err != nil && gerror.Is(err, errorUnavailable)
}
