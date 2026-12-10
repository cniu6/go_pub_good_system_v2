// Package websocket
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package websocket

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcron"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/os/grpool"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gorilla/websocket"
	"hotgo/internal/library/token"
	"net/http"
	"sync"
)

var (
	mctx          = gctx.GetInitCtx()             // 上下文
	clientManager = NewClientManager()            // 客户端管理
	routers       = make(map[string]EventHandler) // 消息路由
	msgGo         = grpool.New(20)                // 消息处理协程池
	lifecycleMu   sync.Mutex
	managerDone   chan struct{}
	clientWorkers sync.WaitGroup
)

const heartbeatJobName = "websocket-timeouts"

// Start 启动
func Start() {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if managerDone != nil {
		return
	}
	managerDone = make(chan struct{})
	go func(done chan struct{}) {
		defer close(done)
		clientManager.start()
	}(managerDone)
	clientManager.ping()
	g.Log().Debug(mctx, "start websocket..")
}

// Stop 停止接收新连接，并等待已有连接读写协程退出后再停止管理器。
func Stop() {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if managerDone == nil {
		return
	}
	gcron.Remove(heartbeatJobName)
	clients := clientManager.GetClients()
	for client := range clients {
		client.close()
	}
	clientWorkers.Wait()
	for client := range clients {
		clientManager.EventUnregister(client)
	}
	clientManager.closeSignal <- struct{}{}
	<-managerDone
	managerDone = nil
}

// 默认不限单条消息大小，一帧就能把内存撑爆
const maxMessageSize = 512 * 1024

// WsPage ws入口
func WsPage(r *ghttp.Request) {
	upGrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		Subprotocols:    []string{token.WebSocketProtocol},
		CheckOrigin: func(r *http.Request) bool {
			return true
		},
	}
	conn, err := upGrader.Upgrade(r.Response.Writer, r.Request, nil)
	if err != nil {
		return
	}
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if managerDone == nil {
		_ = conn.Close()
		return
	}
	conn.SetReadLimit(maxMessageSize)
	currentTime := uint64(gtime.Now().Unix())
	client := NewClient(r, conn, currentTime)
	// 先登记再启动协程，Stop 的快照不会漏掉尚未消费注册事件的连接。
	clientManager.EventRegister(client)
	clientWorkers.Add(2)
	go func() {
		defer clientWorkers.Done()
		client.read()
	}()
	go func() {
		defer clientWorkers.Done()
		client.write()
	}()
}
