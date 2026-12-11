// Package websocket
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package websocket

import (
	"context"
	"net/http"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/text/gstr"
	"hotgo/api/websocket/base"
	"hotgo/internal/consts"
	"hotgo/internal/library/contexts"
	"hotgo/internal/service"
	"hotgo/internal/websocket"
	"hotgo/utility/simple"
)

// Send 通过http发送ws消息
var Send = send{}

type send struct{}

// SendToTag 发送标签消息。广播是管理操作，必须校验后台身份与路由权限。
func (c *send) SendToTag(ctx context.Context, req *base.SendToTagReq) (res *base.SendToTagRes, err error) {
	user := contexts.GetUser(ctx)
	if user == nil || user.App != consts.AppAdmin {
		err = gerror.NewCode(gcode.CodeNotAuthorized, "登录身份已失效，请重新登录！")
		return
	}

	// 默认不在后台菜单中，casbin 没有对应策略，因此仅超管可用；如需开放给其他角色，需在菜单权限中配置该路由
	if !service.AdminMember().VerifySuperId(ctx, user.Id) && !service.AdminRole().Verify(ctx, wsRoutePath(ctx), http.MethodPost) {
		err = gerror.NewCode(gcode.CodeSecurityReason, "你没有访问权限！")
		return
	}
	if _, ok := websocket.ServerOnlyEvent(req.Response.Event); ok {
		err = gerror.NewCode(gcode.CodeInvalidParameter, "该事件不允许通过接口广播")
		return
	}

	tag, event, data := req.Tag, req.Response.Event, req.Response
	simple.SafeGo(ctx, func(ctx context.Context) {
		websocket.SendToTag(tag, &websocket.WResponse{
			Event: event,
			Data:  data,
		})
	})
	return
}

// wsRoutePath 剥离 websocket 应用前缀，得到与后台路由一致的权限标识
func wsRoutePath(ctx context.Context) string {
	r := ghttp.RequestFromCtx(ctx)
	if r == nil {
		return "/send/toTag"
	}
	path := gstr.Replace(r.URL.Path, simple.RouterPrefix(ctx, consts.AppWebSocket), "", 1)
	if path == "" {
		return "/send/toTag"
	}
	return path
}
