// Package router
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package router

import (
	"context"
	"github.com/gogf/gf/v2/net/ghttp"
	"hotgo/internal/consts"
	controller "hotgo/internal/controller/websocket"
	"hotgo/internal/controller/websocket/handler/admin"
	"hotgo/internal/controller/websocket/handler/common"
	"hotgo/internal/service"
	"hotgo/internal/websocket"
	"hotgo/utility/simple"
	"sync"
)

var registerWebSocketHandlers sync.Once

// WebSocket ws路由配置
func WebSocket(ctx context.Context, group *ghttp.RouterGroup) {
	group.Group(simple.RouterPrefix(ctx, consts.AppWebSocket), func(group *ghttp.RouterGroup) {
		group.Middleware()

		// ws连接中间件
		group.Middleware(service.Middleware().WebSocketAuth)

		group.Bind(
			controller.Send, // 通过http发送ws消息，需鉴权防止未授权广播注入
		)

		// ws
		group.GET("/", websocket.WsPage)
	})

	// 消息路由属于进程级注册表，多次启动服务不重复注册同一组处理器。
	registerWebSocketHandlers.Do(func() {
		websocket.RegisterMsg(websocket.EventHandlers{
			"ping":                  common.Site.Ping,      // 心跳
			"join":                  common.Site.Join,      // 加入组
			"quit":                  common.Site.Quit,      // 退出组
			"admin/monitor/trends":  admin.Monitor.Trends,  // 后台监控，动态数据
			"admin/monitor/runInfo": admin.Monitor.RunInfo, // 后台监控，运行信息
		})
	})
	websocket.Start()
}
