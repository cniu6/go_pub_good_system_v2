package sys

import (
	"context"
	"net/http"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/token"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/service"
	"hotgo/internal/websocket"
)

type sSysLoginSession struct{}

func NewSysLoginSession() *sSysLoginSession {
	return &sSysLoginSession{}
}

func init() {
	service.RegisterSysLoginSession(NewSysLoginSession())
}

// resolveTarget 确定会话所属用户，并校验操作者与目标的权限及数据范围。
// 自己操作自己无需额外权限；跨账号必须拥有用户编辑权限且目标位于自身数据范围内。
func (s *sSysLoginSession) resolveTarget(ctx context.Context, requestedId int64) (targetId int64, err error) {
	operatorId := contexts.GetUserId(ctx)
	if operatorId <= 0 {
		return 0, gerror.New("登录身份缺失，请重新登录")
	}

	targetId = requestedId
	if targetId <= 0 {
		targetId = operatorId
	}
	if targetId == operatorId {
		return
	}

	if service.AdminMember().VerifySuperId(ctx, operatorId) {
		return
	}
	if !service.AdminRole().Verify(ctx, "/member/edit", http.MethodPost) {
		return 0, gerror.New("没有权限操作该账号的登录设备")
	}

	// 复用用户管理的数据范围过滤，避免低权管理员越权操作超管或不在可见范围内的用户。
	mod := service.AdminMember().FilterAuthModel(ctx, operatorId)
	if mod == nil {
		return 0, gerror.New("没有权限操作该账号的登录设备")
	}
	count, err := mod.WherePri(targetId).Count()
	if err != nil {
		return 0, gerror.Wrap(err, "校验登录设备数据权限失败")
	}
	if count == 0 {
		return 0, gerror.New("没有权限操作该账号的登录设备")
	}
	return
}

// List 获取登录设备列表，仅返回会话标识，不返回 JWT。
func (s *sSysLoginSession) List(ctx context.Context, in *adminin.LoginSessionListInp) (list []*adminin.LoginSessionModel, err error) {
	if in == nil {
		return nil, gerror.New("查询参数不能为空")
	}
	targetId, err := s.resolveTarget(ctx, in.MemberId)
	if err != nil {
		return
	}

	sessions, err := token.ListSessions(ctx, consts.AppAdmin, targetId, in.Authorization)
	if err != nil {
		return
	}
	list = make([]*adminin.LoginSessionModel, 0, len(sessions))
	for _, item := range sessions {
		list = append(list, &adminin.LoginSessionModel{
			SessionId: item.SessionId,
			LoginAt:   gtime.NewFromTimeStamp(item.LoginAt),
			ExpireAt:  gtime.NewFromTimeStamp(item.ExpireAt),
			Ip:        item.IP,
			UserAgent: item.UserAgent,
			Current:   item.Current,
		})
	}
	return
}

// Kick 踢出指定会话，会话标识无法用于登录，服务端按会话记录定位令牌。
func (s *sSysLoginSession) Kick(ctx context.Context, in *adminin.KickSessionInp) (err error) {
	if in == nil {
		return gerror.New("操作参数不能为空")
	}
	if in.SessionId == "" {
		return gerror.New("会话标识不能为空")
	}
	targetId, err := s.resolveTarget(ctx, in.MemberId)
	if err != nil {
		return
	}
	return token.KickSession(ctx, consts.AppAdmin, targetId, in.SessionId, in.Authorization)
}

// KickConnection 强制下线指定在线连接：鉴权、服务端会话撤销和踢出均由业务层串起，
// 控制器不接触原始令牌，也不依赖建连凭据的跨层 accessor。
func (s *sSysLoginSession) KickConnection(ctx context.Context, connectionID string) (err error) {
	if connectionID == "" {
		return gerror.New("会话标识不能为空")
	}
	client := websocket.Manager().GetClient(connectionID)
	if client == nil || client.User == nil || client.User.Id <= 0 || client.User.App != consts.AppAdmin {
		return gerror.New("客户端已离线")
	}

	// 目标必须在操作者的数据范围内；不按当前登录者的角色放宽到别的账号。
	if _, err = s.resolveTarget(ctx, client.User.Id); err != nil {
		return
	}
	return websocket.KickClient(ctx, client)
}

// UpdateLoginMode 切换登录模式，仅超级管理员可操作，配置写入仍由 SysConfig 负责。
func (s *sSysLoginSession) UpdateLoginMode(ctx context.Context, in *adminin.UpdateLoginModeInp) (revocationPending bool, err error) {
	operatorId := contexts.GetUserId(ctx)
	if operatorId <= 0 {
		return false, gerror.New("登录身份缺失，请重新登录")
	}
	if !service.AdminMember().VerifySuperId(ctx, operatorId) {
		return false, gerror.New("只有超级管理员可以修改登录模式")
	}
	if in == nil {
		return false, gerror.New("操作参数不能为空")
	}
	return service.SysConfig().UpdateLoginMode(ctx, in.MultiLogin)
}
