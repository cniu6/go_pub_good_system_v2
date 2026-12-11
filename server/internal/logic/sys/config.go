// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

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

// InitConfig 初始化系统配置
func (s *sSysConfig) InitConfig(ctx context.Context) {
	if err := s.LoadConfig(ctx); err != nil {
		g.Log().Fatalf(ctx, "InitConfig fail：%+v", err)
	}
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

const loginMultiLoginKey = "loginMultiLogin"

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

// revokeIfModeChanged 模式真正变化时撤销全部旧令牌。放在事务内，失败即回滚整组写入。
func revokeIfModeChanged(ctx context.Context, changed bool) error {
	if !changed {
		return nil
	}
	if err := token.RevokeAll(ctx, consts.AppAdmin); err != nil {
		return gerror.Wrap(err, "切换登录模式后清理旧会话失败")
	}
	return nil
}

// publishLoginMode 仅在事务提交成功后发布新策略与集群同步。
func (s *sSysConfig) publishLoginMode(ctx context.Context, cfg *model.TokenConfig, changed bool) {
	token.SetConfig(cfg)
	if changed {
		global.PublishClusterSync(ctx, consts.ClusterSyncSysconfig, nil)
	}
}

// UpdateLoginMode 专用接口：切换单端/多端登录，写入数据库并立即生效。
func (s *sSysConfig) UpdateLoginMode(ctx context.Context, multiLogin bool) (err error) {
	target := loginModeFromBool(multiLogin)
	// 策略快照先构建，解析失败时不会写入数据库或撤销令牌。
	cfg, err := tokenConfigForMode(ctx, target)
	if err != nil {
		return err
	}
	var changed bool
	err = dao.SysConfig.Transaction(ctx, func(ctx context.Context, _ gdb.TX) (err error) {
		changed, err = s.saveLoginMode(ctx, target)
		if err != nil {
			return
		}
		return revokeIfModeChanged(ctx, changed)
	})
	if err != nil {
		return
	}
	s.publishLoginMode(ctx, cfg, changed)
	return nil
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
func (s *sSysConfig) UpdateConfigByGroup(ctx context.Context, in *sysin.UpdateConfigInp) (err error) {
	if in.Group == "" {
		err = gerror.New("分组不能为空")
		return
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
			// 撤销失败直接回滚整个 login 组，避免其它字段半保存。
			return revokeIfModeChanged(ctx, modeChanged)
		}
		return s.syncUpdate(ctx, in)
	})

	if err != nil {
		return
	}

	// 事务提交成功后才发布新策略；同模式重复保存不撤销令牌。
	if hasLoginMode {
		s.publishLoginMode(ctx, modeCfg, modeChanged)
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
