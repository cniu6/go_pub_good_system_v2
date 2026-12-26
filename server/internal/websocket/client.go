// Package websocket
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package websocket

import (
	"context"
	"sync"
	"time"

	"github.com/gogf/gf/v2/container/garray"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/guid"
	"github.com/gorilla/websocket"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/location"
	"hotgo/internal/library/token"
	"hotgo/internal/model"
	"runtime/debug"
	"sync/atomic"
)

const (
	// 用户连接超时时间
	heartbeatExpirationTime = 5 * 60
)

// 已登录连接空闲令牌校验周期。
const tokenCheckInterval = time.Second

// 单次令牌校验允许的最长时间；缓存后端异常时不能让读写协程无限阻塞。
const tokenCheckTimeout = 2 * time.Second

// 客户端帧读取超时；半开连接或慢速握手不能永久占用读协程。
// 心跳间隔远小于此值，正常连接不会被误断。
const readDeadline = 70 * time.Second

// 发送队列满时按上限记录丢弃计数与最近事件，避免慢消费者静默丢消息。
const maxDroppedEvents = 8

// 用户登录
type login struct {
	UserId int64
	Client *Client
}

// GetKey 读取客户端数据
func (l *login) GetKey() string {
	return GetUserKey(l.UserId)
}

// Client 客户端连接
type Client struct {
	Addr          string          // 客户端地址
	ID            string          // 连接唯一标识
	Socket        *websocket.Conn // 用户连接
	Send          chan *WResponse // 待发送的数据
	SendClose     bool            // 兼容旧字段；生产同步一律使用 done/closeOnce，不读写此字段
	closeSignal   chan struct{}   // 关闭信号
	done          chan struct{}   // 已关闭标记，SendMsg/读写协程据此退出
	closeOnce     sync.Once       // 保证 close 幂等
	terminalKick  atomic.Bool     // 令牌失效后的终止踢出状态；任何关闭路径都必须先读它
	authToken     string          // 建连时使用的令牌，仅用于校验身份是否仍有效
	droppedCount  atomic.Uint64   // 慢消费者丢弃的消息总数，供监控与恢复决策
	droppedEvents garray.StrArray // 最近丢弃的事件名，有界保存便于定位
	FirstTime     uint64          // 首次连接时间
	heartbeatTime atomic.Uint64   // 用户上次心跳时间，跨平台保证原子读写及对齐
	Tags          garray.StrArray // 标签
	User          *model.Identity // 用户信息
	context       context.Context // Custom context for internal usage purpose.
	contextOnce   sync.Once
	IP            string // 客户端IP
	UserAgent     string // 用户代理
}

// NewClient 初始化
func NewClient(r *ghttp.Request, socket *websocket.Conn, firstTime uint64) (client *Client) {
	client = &Client{
		Addr:        socket.RemoteAddr().String(),
		ID:          guid.S(),
		Socket:      socket,
		Send:        make(chan *WResponse, 100),
		SendClose:   false,
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
		authToken:   token.GetAuthorization(r),
		FirstTime:   firstTime,
		User:        contexts.GetUser(r.Context()),
		IP:          location.GetClientIp(r),
		UserAgent:   r.UserAgent(),
		context:     r.Context(),
	}
	client.heartbeatTime.Store(firstTime)
	return
}

// KickClient 在服务端撤销目标连接所属会话后，以最高优先级向该连接写出 kick。
// 凭据只在本包内部读取，绝不通过公共 accessor 暴露原始令牌；撤销失败时不发踢出消息，
// 避免令牌仍然有效却让客户端误以为已被强制下线（断开后仍可凭有效令牌重连）。
func KickClient(ctx context.Context, client *Client) error {
	if client == nil || client.User == nil || client.User.Id <= 0 || client.User.App == "" {
		return gerror.New("客户端已离线")
	}
	if client.authToken == "" {
		return gerror.New("客户端登录凭据缺失")
	}
	if err := token.RevokeAuthorization(ctx, client.authToken); err != nil {
		return err
	}
	client.kickAndClose()
	return nil
}

// isClosed 判断是否已关闭；仅依赖 done channel，不使用裸 bool。
func (c *Client) isClosed() bool {
	if c == nil || c.done == nil {
		return false
	}
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// tokenState 区分凭据无效与会话存储暂不可用：前者需要终止踢出，后者不能把在线连接全部误踢。
type tokenState int

const (
	tokenValid tokenState = iota
	tokenInvalid
	tokenUnavailable
)

// tokenUnavailableBackoff 会话存储暂不可用时的重试间隔；不处理消息也不终止连接。
const tokenUnavailableBackoff = 500 * time.Millisecond

// tokenStatus 校验建连令牌是否仍然有效，不续期。
// 缓存读取错误（超时/连接失败）返回 tokenUnavailable；撤销、世代不匹配、过期或身份不一致返回 tokenInvalid。
func (c *Client) tokenStatus() tokenState {
	if c == nil || c.authToken == "" {
		return tokenInvalid
	}

	if c.User == nil {
		return tokenInvalid
	}
	// 只读校验不续期，直接复用令牌包的批量查询，不构造 HTTP 请求对象。
	ctx, cancel := context.WithTimeout(c.Context(), tokenCheckTimeout)
	defer cancel()
	if err := token.ValidateRawCredentials(ctx, c.authToken, c.User); err != nil {
		if token.IsUnavailable(err) {
			return tokenUnavailable
		}
		return tokenInvalid
	}
	return tokenValid
}

// tokenValid 校验建连令牌是否仍然有效；仅在确定有效时返回 true。
func (c *Client) tokenValid() bool {
	return c.tokenStatus() == tokenValid
}

// kickResponse 构造内部踢出消息。
func kickResponse() *WResponse {
	return &WResponse{
		Event:     "kick",
		Code:      gcode.CodeOK.Code(),
		Timestamp: gtime.Now().Unix(),
	}
}

// kickAndClose 令牌失效时先记录终止踢出状态再关闭连接（供 read 侧使用）。
// 状态不依赖 channel 调度，也不触碰 Send 队列中的敏感消息；
// 只有写协程会写出终止 kick，避免与业务消息并发写 socket。
func (c *Client) kickAndClose() {
	if c == nil {
		return
	}
	c.terminalKick.Store(true)
	c.close()
}

// setWriteDeadline 统一设置写超时，避免 WriteJSON 在客户端不读时无限阻塞。
func (c *Client) setWriteDeadline() {
	if c == nil || c.Socket == nil {
		return
	}
	_ = c.Socket.SetWriteDeadline(time.Now().Add(5 * time.Second))
}

// 读取客户端数据
func (c *Client) read() {
	defer func() {
		if r := recover(); r != nil {
			g.Log().Warningf(mctx, "client read err: %+v, stack:%+v, user:%+v", r, string(debug.Stack()), c.User)
		}
	}()

	defer c.close()

	// 读协程只负责从 socket 取帧；主循环按 1 秒周期检查空闲连接，
	// 并在处理每条消息前紧邻校验令牌，避免长时间阻塞在 ReadMessage 上。
	// 设置读超时，半开连接或慢速握手不能永久占用读协程。
	_ = c.Socket.SetReadDeadline(time.Now().Add(readDeadline))
	type readResult struct {
		message []byte
		err     error
	}
	results := make(chan readResult, 1)
	go func() {
		for {
			_, message, err := c.Socket.ReadMessage()
			// 每次成功读帧后顺延读超时，心跳由前端按 5 秒发送，远低于该阈值。
			if err == nil {
				_ = c.Socket.SetReadDeadline(time.Now().Add(readDeadline))
			}
			select {
			case results <- readResult{message: message, err: err}:
			case <-c.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(tokenCheckInterval)
	defer ticker.Stop()

	for {
		switch c.tokenStatus() {
		case tokenInvalid:
			c.kickAndClose()
			return
		case tokenUnavailable:
			// 会话存储暂不可用：不处理任何消息，也不发送终止 kick，
			// 退避后重试；缓存恢复后连接继续有效，避免一次缓存抖动踢掉所有在线连接。
			g.Log().Warningf(mctx, "websocket client %s token check unavailable, pause message handling", c.ID)
			timer := time.NewTimer(tokenUnavailableBackoff)
			select {
			case <-c.done:
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}

		select {
		case <-c.done:
			return
		case result := <-results:
			if result.err != nil {
				return
			}
			// 消息到达后再校验一次，避免循环顶部校验通过后令牌在 1 秒内被撤销。
			switch c.tokenStatus() {
			case tokenInvalid:
				c.kickAndClose()
				return
			case tokenUnavailable:
				// 无法确认权限时不执行业务消息，等缓存恢复后继续。
				continue
			}
			handlerMsg(c, result.message)
		case <-ticker.C:
			// 下一个循环顶部会再次校验令牌，覆盖空闲连接。
		}
	}
}

// 向客户端写数据
func (c *Client) write() {
	defer func() {
		if r := recover(); r != nil {
			g.Log().Warningf(mctx, "client write err: %+v, stack:%+v, user:%+v", r, string(debug.Stack()), c.User)
		}
	}()
	defer func() {
		c.close()
		_ = c.Socket.Close()
		select {
		case clientManager.Unregister <- c:
		default:
			// 管理器停机或队列满时也要释放连接，不把关闭阻塞在通知队列上。
			clientManager.EventUnregister(c)
		}
	}()

	// writeKick 只在写协程内调用，保证 kick 真正写出后关闭；不经过 SendMsg。
	writeKick := func() {
		c.setWriteDeadline()
		_ = c.Socket.WriteJSON(kickResponse())
	}

	for {
		// 终止踢出是最高优先级且不依赖 channel 调度；任何等待/关闭路径都先检查它。
		if c.terminalKick.Load() {
			writeKick()
			return
		}
		select {
		case <-c.closeSignal:
			if c.terminalKick.Load() {
				writeKick()
			}
			return
		case <-c.done:
			if c.terminalKick.Load() {
				writeKick()
			}
			return
		case message, ok := <-c.Send:
			if !ok {
				if c.terminalKick.Load() {
					writeKick()
				}
				return
			}
			if message == nil {
				continue
			}
			// 其余消息写出前校验令牌；失效时 writer 自己写 kick 再退出，
			// 不通过 kickAndClose（否则 message 被丢弃且 kick 未必能写出）。
			// 会话存储暂不可用时不能写出无法校验权限的数据，也不发终止 kick：
			// 退避等待存储恢复后重新校验同一条消息，避免缓存抖动误断正常连接。
			status := c.tokenStatus()
			aborted := false
			for status == tokenUnavailable {
				timer := time.NewTimer(tokenUnavailableBackoff)
				select {
				case <-c.done:
					timer.Stop()
					aborted = true
				case <-timer.C:
				}
				if aborted || c.terminalKick.Load() {
					break
				}
				status = c.tokenStatus()
			}
			if aborted {
				if c.terminalKick.Load() {
					writeKick()
				}
				return
			}
			if c.terminalKick.Load() || c.isClosed() {
				continue
			}
			if status == tokenInvalid {
				writeKick()
				return
			}
			if c.terminalKick.Load() || c.isClosed() {
				continue
			}
			c.setWriteDeadline()
			_ = c.Socket.WriteJSON(message)
		}
	}
}

// SendMsg 发送数据；写协程退出或队列满时立即丢弃，避免阻塞 manager 主循环。
func (c *Client) SendMsg(msg *WResponse) {
	if c == nil || msg == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			g.Log().Infof(mctx, "SendMsg err:%+v, stack:%+v", r, string(debug.Stack()))
		}
	}()
	if c.Send == nil || c.isClosed() {
		return
	}
	select {
	case c.Send <- msg:
	case <-c.done:
	default:
		// 队列满时记录可观测指标；调用方/监控可据此发现慢消费者，
		// 并在连接恢复后补发关键数据，不再静默丢弃。
		c.droppedCount.Add(1)
		c.droppedEvents.Append(msg.Event)
		for c.droppedEvents.Len() > maxDroppedEvents {
			_, _ = c.droppedEvents.PopLeft()
		}
		g.Log().Warningf(mctx, "websocket client %s send queue full, drop event:%s total:%d",
			c.ID, msg.Event, c.droppedCount.Load())
	}
}

// DroppedMessages 返回慢消费者累计丢弃数与最近事件名（只读快照）。
func (c *Client) DroppedMessages() (uint64, []string) {
	if c == nil {
		return 0, nil
	}
	recent := c.droppedEvents.Slice()
	snapshot := make([]string, len(recent))
	copy(snapshot, recent)
	return c.droppedCount.Load(), snapshot
}

// Context is alias for function GetCtx.
func (c *Client) Context() context.Context {
	c.contextOnce.Do(func() {
		if c.context == nil {
			c.context = gctx.New()
		}
	})
	return c.context
}

// Heartbeat 心跳更新
func (c *Client) Heartbeat(currentTime uint64) {
	c.heartbeatTime.Store(currentTime)
}

// GetHeartbeatTime 获取最近一次心跳，监控读取也必须与心跳写入同步。
func (c *Client) GetHeartbeatTime() uint64 {
	return c.heartbeatTime.Load()
}

// IsHeartbeatTimeout 心跳是否超时
func (c *Client) IsHeartbeatTimeout(currentTime uint64) (timeout bool) {
	if c.GetHeartbeatTime()+heartbeatExpirationTime <= currentTime {
		timeout = true
	}
	return
}

// 关闭客户端
func (c *Client) close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		// 兼容字段：仅供外部只读展示，生产逻辑不依赖它。
		c.SendClose = true
		if c.done != nil {
			close(c.done)
		}
		if c.closeSignal != nil {
			select {
			case c.closeSignal <- struct{}{}:
			default:
			}
		}
		if c.Socket != nil {
			// 解除阻塞中的 ReadMessage；socket 由写协程最终关闭。
			_ = c.Socket.SetReadDeadline(time.Now())
		}
	})
}

// Close 关闭指定客户端连接
func Close(client *Client) {
	if client != nil {
		client.close()
	}
}

// SendSuccess 发送成功消息
func SendSuccess(client *Client, event string, data ...interface{}) {
	d := interface{}(nil)
	if len(data) > 0 {
		d = data[0]
	}
	client.SendMsg(&WResponse{
		Event:     event,
		Data:      d,
		Code:      gcode.CodeOK.Code(),
		Timestamp: gtime.Now().Unix(),
	})
	before(client)
}

// SendError 发送错误消息
func SendError(client *Client, event string, err error) {
	client.SendMsg(&WResponse{
		Event:     event,
		Code:      gcode.CodeNil.Code(),
		ErrorMsg:  err.Error(),
		Timestamp: gtime.Now().Unix(),
	})
	before(client)
}

// before
func before(client *Client) {
	client.Heartbeat(uint64(gtime.Now().Unix()))
}
