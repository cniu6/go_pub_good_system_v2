// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/global"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/payment"
	"hotgo/internal/library/sms"
	"hotgo/internal/library/storager"
	"hotgo/internal/library/token"
	"hotgo/internal/library/wechat"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
	"hotgo/utility/simple"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcron"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gconv"
)

type sSysConfig struct{}

func NewSysConfig() *sSysConfig {
	return &sSysConfig{}
}

func init() {
	service.RegisterSysConfig(NewSysConfig())
}

// loginModeReconcileJob 周期补偿登录模式撤销世代的后台任务名。
const loginModeReconcileJob = "login-mode-pending-reconcile"

// InitConfig 初始化系统配置
func (s *sSysConfig) InitConfig(ctx context.Context) {
	if err := s.LoadConfig(ctx); err != nil {
		g.Log().Fatalf(ctx, "InitConfig fail：%+v", err)
	}
	// 定时补偿：数据库提交成功但缓存暂时不可用时，pending 记录由周期任务重试发布，
	// 不必等到下一次配置加载或集群同步。
	if _, err := gcron.AddSingleton(ctx, "*/30 * * * * *", func(ctx context.Context) {
		if err := reconcileLoginModePending(ctx); err != nil {
			g.Log().Warningf(ctx, "登录模式撤销补偿失败: %+v", err)
		}
	}, loginModeReconcileJob); err != nil {
		g.Log().Warningf(ctx, "注册登录模式撤销补偿任务失败: %+v", err)
	}
	simple.Event().Register(consts.EventServerClose, func(_ context.Context, _ ...interface{}) {
		gcron.Remove(loginModeReconcileJob)
	})
}

// LoadConfig 加载系统配置
func (s *sSysConfig) LoadConfig(ctx context.Context) (err error) {
	wx, err := s.GetWechat(ctx)
	if err != nil {
		return
	}
	wechat.SetConfig(wx)

	pay, err := s.GetPay(ctx)
	if err != nil {
		return
	}
	payment.SetConfig(pay)

	upload, err := s.GetUpload(ctx)
	if err != nil {
		return
	}
	storager.SetConfig(upload)

	sm, err := s.GetSms(ctx)
	if err != nil {
		return
	}
	sms.SetConfig(sm)

	tk, err := s.GetLoadToken(ctx)
	if err != nil {
		return
	}
	token.SetConfig(tk)

	// 启动时补偿提交后尚未发布的登录模式撤销；失败只告警，不阻断其他配置加载。
	if err = reconcileLoginModePending(ctx); err != nil {
		g.Log().Warningf(ctx, "登录模式撤销补偿失败: %+v", err)
		err = nil
	}

	// 更多
	// ...
	return
}

// GetLogin 获取登录配置
func (s *sSysConfig) GetLogin(ctx context.Context) (conf *model.LoginConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "login"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	if err != nil {
		return
	}
	// 极验未配置密钥时降级回图形码，避免后台误配导致所有人无法登录
	if conf.CaptchaType == consts.CaptchaTypeGeetest && (conf.GeetestId == "" || conf.GeetestKey == "") {
		conf.CaptchaType = consts.CaptchaTypeString
	}
	return
}

// GetWechat 获取微信配置
func (s *sSysConfig) GetWechat(ctx context.Context) (conf *model.WechatConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "wechat"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetPay 获取支付配置
func (s *sSysConfig) GetPay(ctx context.Context) (conf *model.PayConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "pay"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetSms 获取短信配置
func (s *sSysConfig) GetSms(ctx context.Context) (conf *model.SmsConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "sms"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetGeo 获取地理配置
func (s *sSysConfig) GetGeo(ctx context.Context) (conf *model.GeoConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "geo"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetUpload 获取上传配置
func (s *sSysConfig) GetUpload(ctx context.Context) (conf *model.UploadConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "upload"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetSmtp 获取邮件配置
func (s *sSysConfig) GetSmtp(ctx context.Context) (conf *model.EmailConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "smtp"})
	if err != nil {
		return
	}
	if err = gconv.Scan(models.List, &conf); err != nil {
		return
	}

	conf.Addr = fmt.Sprintf("%s:%d", conf.Host, conf.Port)

	return
}

// GetBasic 获取基础配置
func (s *sSysConfig) GetBasic(ctx context.Context) (conf *model.BasicConfig, err error) {
	models, err := s.GetConfigByGroup(ctx, &sysin.GetConfigInp{Group: "basic"})
	if err != nil {
		return
	}
	err = gconv.Scan(models.List, &conf)
	return
}

// GetLoadTCP 获取本地tcp配置
func (s *sSysConfig) GetLoadTCP(ctx context.Context) (conf *model.TCPConfig, err error) {
	err = g.Cfg().MustGet(ctx, "tcp").Scan(&conf)
	return
}

// GetLoadGenerate 获取本地生成配置
func (s *sSysConfig) GetLoadGenerate(ctx context.Context) (conf *model.GenerateConfig, err error) {
	err = g.Cfg().MustGet(ctx, "hggen").Scan(&conf)
	return
}

const (
	loginMultiLoginKey = "loginMultiLogin"
	// loginPolicyGroup 是登录策略专用的内部配置分组，禁止经通用配置接口读写。
	loginPolicyGroup = "__session_policy"
	// loginPolicyPendingKey 保存尚未发布到缓存的全局登录世代与目标模式。
	loginPolicyPendingKey = "__login_mode_pending"
)

// loginModeFromBool 把专用接口的布尔入参转换为数据库存值：1=多端，2=单端。
func loginModeFromBool(multiLogin bool) int {
	if multiLogin {
		return 1
	}
	return 2
}

// normalizeLoginMode 统一解析 generic /config/update 传来的登录模式，只接受 1/2 或明确布尔值。
func normalizeLoginMode(value interface{}) (int, error) {
	switch v := value.(type) {
	case bool:
		return loginModeFromBool(v), nil
	case int:
		if v == 1 || v == 2 {
			return v, nil
		}
	case int64:
		if v == 1 || v == 2 {
			return int(v), nil
		}
	case float64:
		// HTTP JSON 数字默认解析为 float64，仅接受精确的 1/2。
		if v == 1 || v == 2 {
			return int(v), nil
		}
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, 64)
		if err == nil && (n == 1 || n == 2) {
			return int(n), nil
		}
	case string:
		switch v {
		case "1", "true", "True", "TRUE":
			return 1, nil
		case "2", "false", "False", "FALSE":
			return 2, nil
		}
	}
	return 0, gerror.New("登录模式只能是 1（多端）或 2（单端）")
}

// loginModeDefault 读取 YAML 中的兜底登录模式，老库缺行时按此运行。
func loginModeDefault(ctx context.Context) int {
	return loginModeFromBool(g.Cfg().MustGet(ctx, "token.multiLogin", true).Bool())
}

// isMissingLoginModeValue gdb.Value 无行时可能返回 nil/空 Var 且 err 为 nil，不能只看 ErrNoRows。
func isMissingLoginModeValue(err error, value gdb.Value) bool {
	if errors.Is(err, sql.ErrNoRows) {
		return true
	}
	return err == nil && (value == nil || value.IsNil())
}

// loginModeNeedsRevoke 只有模式真正变化才需要撤销全部旧令牌。
func loginModeNeedsRevoke(target, current int) bool {
	return target != current
}

// canChangeLoginMode 只有超级管理员可以真正改变登录模式。
func canChangeLoginMode(ctx context.Context) bool {
	operatorId := contexts.GetUserId(ctx)
	return operatorId > 0 && service.AdminMember().VerifySuperId(ctx, operatorId)
}

// GetLoadToken 获取本地token配置。
// 单端/多端登录优先读取数据库中的 login 分组配置；缺行回退配置文件，但数据库错误必须返回。
func (s *sSysConfig) GetLoadToken(ctx context.Context) (conf *model.TokenConfig, err error) {
	err = g.Cfg().MustGet(ctx, "token").Scan(&conf)
	if err != nil || conf == nil {
		return
	}
	cols := dao.SysConfig.Columns()
	value, err := dao.SysConfig.Ctx(ctx).
		Fields(cols.Value).
		Where(cols.Key, loginMultiLoginKey).
		Where(cols.Group, "login").
		Value()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, gerror.Wrap(err, "读取登录模式配置失败")
	}
	if isMissingLoginModeValue(err, value) {
		return conf, nil
	}
	mode, err := normalizeLoginMode(value.String())
	if err != nil {
		return nil, err
	}
	conf.MultiLogin = mode == 1
	return
}

// saveLoginMode 在事务内写入登录模式；缺行时自动补一条完整配置。
// 返回 changed 表示模式是否真的发生变化，只有变化时才需要撤销全部旧令牌。
func (s *sSysConfig) saveLoginMode(ctx context.Context, target int) (changed bool, err error) {
	cols := dao.SysConfig.Columns()
	value, err := dao.SysConfig.Ctx(ctx).
		Fields(cols.Value).
		Where(cols.Key, loginMultiLoginKey).
		Where(cols.Group, "login").
		Value()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, gerror.Wrap(err, "读取原登录模式失败")
	}
	missing := isMissingLoginModeValue(err, value)

	current := loginModeDefault(ctx)
	if !missing {
		current, err = normalizeLoginMode(value.String())
		if err != nil {
			return false, err
		}
	}
	changed = loginModeNeedsRevoke(target, current)
	if changed && !canChangeLoginMode(ctx) {
		return false, gerror.New("只有超级管理员可以修改登录模式")
	}

	if missing {
		// default_value 必填；时间字段交给 ORM/数据库默认值，不在业务层手写。
		_, err = dao.SysConfig.Ctx(ctx).Data(g.Map{
			cols.Group:        "login",
			cols.Name:         "多端登录开关",
			cols.Type:         consts.ConfigTypeInt,
			cols.Key:          loginMultiLoginKey,
			cols.Value:        strconv.Itoa(target),
			cols.DefaultValue: strconv.Itoa(loginModeDefault(ctx)),
			cols.Status:       consts.StatusEnabled,
		}).Insert()
		if err != nil {
			return false, gerror.Wrap(err, "创建登录模式配置失败")
		}
		return
	}
	if !changed {
		return
	}
	if _, err = dao.SysConfig.Ctx(ctx).
		Where(cols.Key, loginMultiLoginKey).
		Where(cols.Group, "login").
		Data(g.Map{cols.Value: strconv.Itoa(target)}).
		Update(); err != nil {
		return false, gerror.Wrap(err, "保存登录模式失败")
	}
	return
}

// tokenConfigForMode 按 YAML 基线生成本次要发布的令牌策略，只用目标模式覆盖数据库值。
func tokenConfigForMode(ctx context.Context, target int) (*model.TokenConfig, error) {
	cfg := new(model.TokenConfig)
	if err := g.Cfg().MustGet(ctx, "token").Scan(cfg); err != nil {
		return nil, err
	}
	cfg.MultiLogin = target == 1
	return cfg, nil
}

// loginModePending 是 durable 的换代同步记录：DB 配置提交时一起写入，
// 缓存发布成功后才条件删除。它让“已提交但缓存不可用”可以重试，而不是静默不一致。
type loginModePending struct {
	Id         int64  `json:"-"` // 数据库主键，仅内部清理使用
	Epoch      string `json:"epoch"`
	Mode       int    `json:"mode"`
	OperatorId int64  `json:"operatorId"`
}

// writeLoginModePending 在同一事务内写入待同步世代。事务回滚时该行一并回滚，
// 因此数据库回滚不会撤销任何有效会话。
func writeLoginModePending(ctx context.Context, target int, epoch string) error {
	if epoch == "" {
		return gerror.New("登录模式撤销世代不能为空")
	}
	pending := &loginModePending{
		Epoch:      epoch,
		Mode:       target,
		OperatorId: contexts.GetUserId(ctx),
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return gerror.Wrap(err, "编码登录模式撤销记录失败")
	}
	cols := dao.SysConfig.Columns()
	_, err = dao.SysConfig.Ctx(ctx).Data(g.Map{
		cols.Group:        loginPolicyGroup,
		cols.Name:         "登录模式待同步撤销",
		cols.Type:         consts.ConfigTypeString,
		cols.Key:          loginPolicyPendingKey,
		cols.Value:        string(raw),
		cols.DefaultValue: "",
		cols.Status:       consts.StatusEnabled,
	}).Insert()
	if err != nil {
		return gerror.Wrap(err, "记录登录模式撤销状态失败")
	}
	return nil
}

// readLoginModePending 读取当前待同步记录；缺行表示无需同步。
// lock 为 true 时在事务中对行加锁，用于发布阶段的读改写串行化。
func readLoginModePending(ctx context.Context, lock bool) (*loginModePending, error) {
	cols := dao.SysConfig.Columns()
	model := dao.SysConfig.Ctx(ctx).
		Fields(cols.Value, cols.Id).
		Where(cols.Group, loginPolicyGroup).
		Where(cols.Key, loginPolicyPendingKey).
		OrderDesc(cols.Id)
	if lock {
		model = model.LockUpdate()
	}
	record, err := model.One()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, gerror.Wrap(err, "读取登录模式撤销状态失败")
	}
	if err != nil || record == nil || record.IsEmpty() {
		return nil, nil
	}
	row := record.Map()
	pending := new(loginModePending)
	if err = json.Unmarshal([]byte(gconv.String(row[cols.Value])), pending); err != nil {
		return nil, gerror.Wrap(err, "登录模式撤销状态损坏")
	}
	pending.Id = gconv.Int64(row[cols.Id])
	if pending.Epoch == "" {
		return nil, gerror.New("登录模式撤销状态缺少世代")
	}
	return pending, nil
}

// reconcileLoginModePending 发布待同步世代并按值条件清理记录。
// 在事务内对 pending 行加写锁并重新读取，锁内完成缓存发布与条件删除：
// 旧任务即便先拿到锁也只能发布被锁住的当前世代，不能覆盖后写入的新记录；
// token.ApplyGlobalEpoch 的单调校验作为第二道保障。缓存异常保留数据库记录供下次重试。
func reconcileLoginModePending(ctx context.Context) error {
	return dao.SysConfig.Transaction(ctx, func(txCtx context.Context, _ gdb.TX) (err error) {
		pending, err := readLoginModePending(txCtx, true)
		if err != nil || pending == nil {
			return err
		}
		if err = token.ApplyGlobalEpoch(txCtx, consts.AppAdmin, pending.Epoch); err != nil {
			return gerror.Wrap(err, "发布登录模式撤销世代失败，将在下次同步重试")
		}
		cols := dao.SysConfig.Columns()
		// 删除当前及更早的待同步记录；更高 id 的新记录留给持有它的任务处理。
		if _, err = dao.SysConfig.Ctx(txCtx).
			Where(cols.Group, loginPolicyGroup).
			Where(cols.Key, loginPolicyPendingKey).
			WhereLTE(cols.Id, pending.Id).
			Delete(); err != nil {
			return gerror.Wrap(err, "清理登录模式撤销状态失败，将在下次同步重试")
		}
		return nil
	})
}

func mustPendingJSON(pending *loginModePending) string {
	raw, _ := json.Marshal(pending)
	return string(raw)
}

// newPolicyEpoch 生成带单调时间前缀的换代标识：
// 前 16 位为零填充的 UnixNano 十六进制，保证新世代的排序键始终大于旧世代；
// 后缀为随机值，避免并发换代碰撞。格式：16位时间-hex + "-" + 16位随机-hex。
func newPolicyEpoch() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", gerror.Wrap(err, "生成登录世代失败")
	}
	return fmt.Sprintf("%016x-%s", uint64(time.Now().UnixNano()), hex.EncodeToString(buf[:8])), nil
}

// stageLoginModeRevoke 在事务内准备新一轮全局世代并写入 durable 待同步记录。
func stageLoginModeRevoke(ctx context.Context, changed bool, target int) (epoch string, err error) {
	if !changed {
		return "", nil
	}
	epoch, err = newPolicyEpoch()
	if err != nil {
		return "", err
	}
	if err = writeLoginModePending(ctx, target, epoch); err != nil {
		return "", err
	}
	return epoch, nil
}

// publishLoginMode 仅在事务提交成功后发布新策略、补偿撤销旧令牌并同步集群。
// 每次调用都尝试处理持久化的 pending，避免同模式重复保存时漏掉上次失败的撤销。
// 失败时数据库已提交，调用方照常完成配置切换并返回待补偿标记。
func (s *sSysConfig) publishLoginMode(ctx context.Context, cfg *model.TokenConfig, changed bool) (published bool) {
	token.SetConfig(cfg)
	published = true
	if err := reconcileLoginModePending(ctx); err != nil {
		published = false
		g.Log().Warningf(ctx, "登录模式撤销待同步，等待下次补偿: %+v", err)
	}
	if changed {
		global.PublishClusterSync(ctx, consts.ClusterSyncSysconfig, nil)
	}
	return published
}

// UpdateLoginMode 专用接口：切换单端/多端登录，写入数据库并立即生效。
func (s *sSysConfig) UpdateLoginMode(ctx context.Context, multiLogin bool) (revocationPending bool, err error) {
	target := loginModeFromBool(multiLogin)
	// 策略快照先构建，解析失败时不会写入数据库或撤销令牌。
	cfg, err := tokenConfigForMode(ctx, target)
	if err != nil {
		return false, err
	}
	var changed bool
	err = dao.SysConfig.Transaction(ctx, func(ctx context.Context, _ gdb.TX) (err error) {
		changed, err = s.saveLoginMode(ctx, target)
		if err != nil {
			return
		}
		_, err = stageLoginModeRevoke(ctx, changed, target)
		return err
	})
	if err != nil {
		return
	}
	revocationPending = !s.publishLoginMode(ctx, cfg, changed)
	return revocationPending, nil
}

// GetLoadLog 获取本地日志配置
func (s *sSysConfig) GetLoadLog(ctx context.Context) (conf *model.LogConfig, err error) {
	err = g.Cfg().MustGet(ctx, "system.log").Scan(&conf)
	return
}

// GetLoadServeLog 获取本地服务日志配置
func (s *sSysConfig) GetLoadServeLog(ctx context.Context) (conf *model.ServeLogConfig, err error) {
	err = g.Cfg().MustGet(ctx, "system.serveLog").Scan(&conf)
	return
}

// GetConfigByGroup 获取指定分组的配置
func (s *sSysConfig) GetConfigByGroup(ctx context.Context, in *sysin.GetConfigInp) (res *sysin.GetConfigModel, err error) {
	if in.Group == "" {
		err = gerror.New("分组不能为空")
		return
	}
	// 内部策略分组仅服务内部同步，禁止经通用配置接口读取。
	if in.Group == loginPolicyGroup {
		return nil, gerror.New("配置分组不存在")
	}

	var models []*entity.SysConfig
	cols := dao.SysConfig.Columns()
	if err = dao.SysConfig.Ctx(ctx).Fields(cols.Key, cols.Value, cols.Type).Where(cols.Group, in.Group).Scan(&models); err != nil {
		err = gerror.Wrapf(err, "获取配置分组[ %v ]失败，请稍后重试！", in.Group)
		return
	}

	res = new(sysin.GetConfigModel)
	if len(models) > 0 {
		res.List = make(g.Map, len(models))
		for _, v := range models {
			val, err := s.ConversionType(ctx, v)
			if err != nil {
				return nil, err
			}
			res.List[v.Key] = val
		}
	}
	// 老库缺行时也要给前端有效默认值，与 GetLoadToken 的 YAML 回退保持一致。
	if in.Group == "login" {
		if res.List == nil {
			res.List = make(g.Map)
		}
		if _, ok := res.List[loginMultiLoginKey]; !ok {
			res.List[loginMultiLoginKey] = loginModeDefault(ctx)
		}
	}

	res.List = simple.FilterMaskDemo(ctx, res.List)
	return
}

// ConversionType 转换类型
func (s *sSysConfig) ConversionType(ctx context.Context, models *entity.SysConfig) (value interface{}, err error) {
	if models == nil {
		err = gerror.New("数据不存在")
		return
	}
	return consts.ConvType(models.Value, models.Type), nil
}

// UpdateConfigByGroup 更新指定分组的配置
func (s *sSysConfig) UpdateConfigByGroup(ctx context.Context, in *sysin.UpdateConfigInp) (revocationPending bool, err error) {
	if in.Group == "" {
		err = gerror.New("分组不能为空")
		return
	}
	// 内部策略分组只能由登录模式安全链写入，禁止通用接口篡改。
	if in.Group == loginPolicyGroup {
		return false, gerror.New("配置分组不存在")
	}
	for k := range in.List {
		if k == loginPolicyPendingKey || k == loginMultiLoginKey && in.Group != "login" {
			return false, gerror.New("配置键不合法")
		}
	}
	var (
		mod    = dao.SysConfig.Ctx(ctx)
		models []*entity.SysConfig
	)

	if err = mod.Where("group", in.Group).Scan(&models); err != nil {
		return
	}

	// 登录模式走专用安全链；只在 login 分组提交且确实携带该键时处理。
	var loginModeTarget int
	var hasLoginMode bool
	if in.Group == "login" {
		if raw, ok := in.List[loginMultiLoginKey]; ok {
			loginModeTarget, err = normalizeLoginMode(raw)
			if err != nil {
				return
			}
			hasLoginMode = true
		}
	}

	// 策略快照在事务前构建，避免提交后才发现配置无法解析。
	var modeCfg *model.TokenConfig
	if hasLoginMode {
		modeCfg, err = tokenConfigForMode(ctx, loginModeTarget)
		if err != nil {
			return
		}
	}

	var modeChanged bool
	err = dao.SysConfig.Transaction(ctx, func(ctx context.Context, _ gdb.TX) (err error) {
		for k, v := range in.List {
			if k == loginMultiLoginKey && hasLoginMode {
				continue
			}
			row := s.getConfigByKey(k, models)
			// 新增
			if row == nil {
				err = gerror.Newf("暂不支持从前台添加变量，请先在数据库表[%v]中配置变量：%v", dao.SysConfig.Table(), k)
				return
			}

			// 更新
			_, err = dao.SysConfig.Ctx(ctx).Where("id", row.Id).Data(g.Map{"value": v, "updated_at": gtime.Now()}).Update()
			if err != nil {
				return
			}
		}
		if hasLoginMode {
			modeChanged, err = s.saveLoginMode(ctx, loginModeTarget)
			if err != nil {
				return
			}
			// 待同步记录与配置同事务写入；数据库回滚时一并撤销，不会误踢任何会话。
			_, err = stageLoginModeRevoke(ctx, modeChanged, loginModeTarget)
			return err
		}
		return s.syncUpdate(ctx, in)
	})

	if err != nil {
		return
	}

	// 事务提交成功后才发布新策略；同模式重复保存不撤销令牌。
	if hasLoginMode {
		revocationPending = !s.publishLoginMode(ctx, modeCfg, modeChanged)
	} else {
		global.PublishClusterSync(ctx, consts.ClusterSyncSysconfig, nil)
	}
	return
}

func (s *sSysConfig) getConfigByKey(key string, models []*entity.SysConfig) *entity.SysConfig {
	if len(models) == 0 {
		return nil
	}

	for _, v := range models {
		if key == v.Key {
			return v
		}
	}
	return nil
}

// syncUpdate 同步更新一些加载配置
func (s *sSysConfig) syncUpdate(ctx context.Context, in *sysin.UpdateConfigInp) (err error) {
	var cfg any
	switch in.Group {
	case "wechat":
		cfg, err = s.GetWechat(ctx)
		if err == nil {
			wechat.SetConfig(cfg.(*model.WechatConfig))
		}
	case "pay":
		cfg, err = s.GetPay(ctx)
		if err == nil {
			payment.SetConfig(cfg.(*model.PayConfig))
		}
	case "upload":
		cfg, err = s.GetUpload(ctx)
		if err == nil {
			storager.SetConfig(cfg.(*model.UploadConfig))
		}
	case "sms":
		cfg, err = s.GetSms(ctx)
		if err == nil {
			sms.SetConfig(cfg.(*model.SmsConfig))
		}
	case "login":
		// 登录分组里包含单端/多端登录开关，保存后刷新令牌配置
		var tk *model.TokenConfig
		tk, err = s.GetLoadToken(ctx)
		if err == nil {
			token.SetConfig(tk)
		}
	}

	if err != nil {
		err = gerror.Newf("syncUpdate %v conifg fail：%+v", in.Group, err.Error())
	}
	return
}

// ClusterSync 集群同步
func (s *sSysConfig) ClusterSync(ctx context.Context, message *gredis.Message) {
	if err := s.LoadConfig(ctx); err != nil {
		g.Log().Errorf(ctx, "ClusterSync fail：%+v", err)
	}
}
