package websocket

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"github.com/gorilla/websocket"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/token"
	"hotgo/internal/model"
)

// wsTestEnv 隔离的测试环境：内存缓存 + token 配置，不依赖 DB/Redis。
type wsTestEnv struct {
	oldCfg   gcfg.Adapter
	oldToken *model.TokenConfig
}

func setupWSTestEnv(t *testing.T) {
	t.Helper()
	env := &wsTestEnv{
		oldCfg: g.Cfg().GetAdapter(),
	}
	content, err := gcfg.NewAdapterContent("cache:\n  adapter: memory\nsystem:\n  isCluster: false\n")
	if err != nil {
		t.Fatal(err)
	}
	g.Cfg().SetAdapter(content)
	if err := cache.SetAdapter(context.Background()); err != nil {
		t.Fatal(err)
	}
	env.oldToken = token.GetConfig()
	token.SetConfig(&model.TokenConfig{
		SecretKey: "ws-test-signing-key", Expires: 3600,
		AutoRefresh: false, RefreshInterval: 1, MaxRefreshTimes: 0,
		MultiLogin: true,
	})
	t.Cleanup(func() {
		token.SetConfig(env.oldToken)
		g.Cfg().SetAdapter(env.oldCfg)
	})
}

// wsTestClient 建立一对真实 WebSocket 连接并启动 Client 的读写协程。
type wsTestClient struct {
	client *Client
	server *websocket.Conn // 业务侧（服务端 conn，NewClient 持有）
	remote *websocket.Conn // 测试侧（模拟前端）
	serverHTTP *httptest.Server
}

// newWSClientPair 通过真实 HTTP upgrade 构造 Client，并启动其读写协程。
// auth 为空表示测试内部构造的不带令牌连接（用于 DelUsers/SendMsg 等非鉴权测试）。
func newWSClientPair(t *testing.T, auth string, user *model.Identity) *wsTestClient {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

	// 建连请求带上 header/query，模拟真实 WS 握手。
	handshake := make(chan struct{})
	var serverConn *websocket.Conn
	var upgradeErr error
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverConn, upgradeErr = upgrader.Upgrade(w, r, nil)
		close(handshake)
	}))
	t.Cleanup(srv.Close)

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.Scheme = "ws"
	header := http.Header{}
	if auth != "" {
		header.Set("Authorization", "Bearer "+auth)
	}
	remote, upgrade, err := websocket.DefaultDialer.Dial(u.String(), header)
	if err != nil {
		if upgrade != nil {
			_ = upgrade.Body.Close()
		}
		t.Fatalf("dial websocket: %v", err)
	}
	<-handshake
	if upgradeErr != nil {
		t.Fatal(upgradeErr)
	}
	t.Cleanup(func() { _ = remote.Close() })

	// 构造 ghttp.Request（只有 URL/header，无 body），并注入用户身份。
	httpReq := httptest.NewRequest(http.MethodGet, srv.URL, nil)
	if auth != "" {
		httpReq.Header.Set("Authorization", "Bearer "+auth)
	}
	r := &ghttp.Request{Request: httpReq}
	if user != nil {
		contexts.Init(r, &model.Context{})
		contexts.SetUser(r.Context(), user)
	}

	client := NewClient(r, serverConn, uint64(time.Now().Unix()))
	pair := &wsTestClient{client: client, server: serverConn, remote: remote, serverHTTP: srv}
	registerForTest(t, client)
	go client.read()
	go client.write()
	t.Cleanup(func() {
		client.close()
		unregisterForTest(client)
	})
	return pair
}

// registerForTest/unregisterForTest 在没有启动 manager.start() 时直接维护管理器索引。
func registerForTest(t *testing.T, client *Client) {
	t.Helper()
	clientManager.AddClients(client)
	if client.User != nil {
		clientManager.AddUsers(GetUserKey(client.User.Id), client)
	}
}

func unregisterForTest(client *Client) {
	clientManager.DelClients(client)
	clientManager.DelUsers(client)
	client.close()
}

// newTestIdentity 准备一个通过 token.Login 获得有效令牌的真实用户。
func newTestIdentity(t *testing.T, id int64) (*model.Identity, string) {
	t.Helper()
	user := &model.Identity{Id: id, App: consts.AppAdmin, Username: "ws-test"}
	header, _, err := token.Login(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return user, header
}

// TestRevokedTokenKicksWebSocket 令牌撤销后，空闲连接在 1 秒检查周期内收到内部 kick 并被关闭。
func TestRevokedTokenKicksWebSocket(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91001)
	pair := newWSClientPair(t, header, user)

	// 等待连接稳定，但不读取（gorilla 读超时后连接不可复用）。
	time.Sleep(200 * time.Millisecond)

	// 撤销全部令牌；不触碰 WS 内部状态。
	if err := token.RevokeUser(context.Background(), user.App, user.Id); err != nil {
		t.Fatal(err)
	}

	_ = pair.remote.SetReadDeadline(time.Now().Add(3 * time.Second))
	var reply WResponse
	if err := pair.remote.ReadJSON(&reply); err != nil {
		t.Fatalf("expected kick frame after revocation: %v", err)
	}
	if reply.Event != "kick" {
		t.Fatalf("expected kick event, got %q", reply.Event)
	}
}

// TestRevokedTokenRejectsMessage 令牌撤销后，即使客户端继续发消息也不会处理业务事件。
func TestRevokedTokenRejectsMessage(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91002)
	pair := newWSClientPair(t, header, user)

	if err := token.RevokeUser(context.Background(), user.App, user.Id); err != nil {
		t.Fatal(err)
	}

	_ = pair.remote.SetWriteDeadline(time.Now().Add(time.Second))
	if err := pair.remote.WriteJSON(WRequest{Event: "ping"}); err != nil {
		t.Fatal(err)
	}
	_ = pair.remote.SetReadDeadline(time.Now().Add(3 * time.Second))
	var reply WResponse
	if err := pair.remote.ReadJSON(&reply); err != nil {
		t.Fatalf("expected kick frame: %v", err)
	}
	if reply.Event != "kick" {
		t.Fatalf("expected kick event, got %q", reply.Event)
	}
}

// TestTokenFailClosedWhenCacheUnavailable 缓存读取异常时按失效处理，不续期、不连接。
func TestTokenFailClosedWhenCacheUnavailable(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91003)
	// 删除令牌缓存后 PeekLoginUser 失败；tokenValid 必须 fail closed。
	if _, err := cache.Instance().Remove(context.Background(), token.GetTokenKey(user.App, token.GetAuthKey(header))); err != nil {
		t.Fatal(err)
	}
	c := &Client{authToken: header, User: user}
	if c.tokenValid() {
		t.Fatal("tokenValid must fail closed when cache entry is gone")
	}
}

// TestDelUsersOnlyRemovesOneConnection 同一 uid 多个连接，删除一个不能删掉全部。
func TestDelUsersOnlyRemovesOneConnection(t *testing.T) {
	manager := NewClientManager()
	u := &model.Identity{Id: 92001, App: consts.AppAdmin}
	c1 := &Client{ID: "conn-1", Addr: "127.0.0.1:1001", User: u}
	c2 := &Client{ID: "conn-2", Addr: "127.0.0.1:1002", User: u}
	key := GetUserKey(u.Id)
	manager.AddUsers(key, c1)
	manager.AddUsers(key, c2)

	if !manager.DelUsers(c1) {
		t.Fatal("DelUsers should report removing c1")
	}
	clients := manager.GetUserClient(u.Id)
	if len(clients) != 1 || clients[0] != c2 {
		t.Fatalf("expected only c2 to remain, got %v", clients)
	}
	if !manager.DelUsers(c2) {
		t.Fatal("DelUsers should report removing c2")
	}
	if len(manager.GetUserClient(u.Id)) != 0 {
		t.Fatal("all connections should be removed")
	}
}

// TestCloseIdempotent close 幂等，重复调用不阻塞、不 panic。
func TestCloseIdempotent(t *testing.T) {
	c := &Client{
		ID:          "close-idempotent",
		Send:        make(chan *WResponse, 1),
		SendClose:   false,
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.close()
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close() blocked or deadlocked")
	}
	if !c.isClosed() {
		t.Fatal("client should be marked closed")
	}
}

// TestSendMsgDoesNotBlockManager 写协程退出后 SendMsg 应立即返回，不阻塞 manager 主循环。
func TestSendMsgDoesNotBlockManager(t *testing.T) {
	c := &Client{
		ID:          "send-nonblock",
		Send:        make(chan *WResponse, 1),
		SendClose:   false,
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	c.close() // 模拟写协程已退出
	start := time.Now()
	c.SendMsg(&WResponse{Event: "ping"})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("SendMsg blocked for %v after client closed", elapsed)
	}

	// 队列满且写协程不在时也不能阻塞。
	c2 := &Client{
		ID:          "send-full",
		Send:        make(chan *WResponse, 1),
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	c2.Send <- &WResponse{Event: "first"}
	start = time.Now()
	c2.SendMsg(&WResponse{Event: "second"})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("SendMsg blocked for %v on full queue", elapsed)
	}
}

// TestTokenValidChecksRealConnection 正常带令牌连接应通过校验。
func TestTokenValidChecksRealConnection(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91004)
	pair := newWSClientPair(t, header, user)
	if !pair.client.tokenValid() {
		t.Fatal("valid authenticated connection must pass token validation")
	}
}

// TestAuthorizationFromQuery 兼容 query 参数里的 authorization（部分 WS 客户端不支持自定义 header）。
func TestAuthorizationFromQuery(t *testing.T) {
	setupWSTestEnv(t)
	_, header := newTestIdentity(t, 91005)
	httpReq := httptest.NewRequest(http.MethodGet, "http://example.test/ws?authorization="+url.QueryEscape(header), nil)
	r := &ghttp.Request{Request: httpReq}
	if got := token.GetAuthorization(r); !strings.EqualFold(got, header) {
		t.Fatalf("query authorization not parsed: got %q", got)
	}
}

// TestCloseSignalDropsQueuedMessagesOnRevocation 撤销后排队的敏感消息不得写出，
// 关闭时只允许内部 kick 写出，其他消息一律丢弃。
func TestCloseSignalDropsQueuedMessagesOnRevocation(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91006)
	pair := newWSClientPair(t, header, user)

	// 先塞一条敏感消息到待发队列（模拟撤销前已入队但未写出）。
	pair.client.SendMsg(&WResponse{Event: "private-message", Data: "secret", Timestamp: 1})
	// 再排一个内部 kick（模拟 token 失效后 read 侧投递）。
	pair.client.SendMsg(kickResponse())

	// 触发撤销，读循环会在最多 1 秒内发现失效并调用 kickAndClose。
	if err := token.RevokeUser(context.Background(), user.App, user.Id); err != nil {
		t.Fatal(err)
	}

	_ = pair.remote.SetReadDeadline(time.Now().Add(3 * time.Second))
	var first WResponse
	if err := pair.remote.ReadJSON(&first); err != nil {
		t.Fatalf("expected kick frame: %v", err)
	}
	if first.Event != "kick" {
		t.Fatalf("expected kick first, got %q", first.Event)
	}
	// 撤销后排队的敏感消息必须被丢弃，不能再读到。
	_ = pair.remote.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	var second WResponse
	if err := pair.remote.ReadJSON(&second); err == nil {
		t.Fatalf("queued message leaked after revocation: event=%q", second.Event)
	}
}

// TestWriterWritesKickWhenTokenInvalid writer 在写出前发现令牌失效时，
// 必须自己把 kick 写出再退出，不能只入队后就 return。
func TestWriterWritesKickWhenTokenInvalid(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91007)
	pair := newWSClientPair(t, header, user)

	// 撤销令牌，不关闭 client（不触发 read 侧的 closeSignal 路径）。
	if err := token.RevokeUser(context.Background(), user.App, user.Id); err != nil {
		t.Fatal(err)
	}

	// 通过 HTTP 侧排一条普通消息；writer 发现令牌失效后应写 kick。
	pair.client.SendMsg(&WResponse{Event: "status-update", Timestamp: 1})

	_ = pair.remote.SetReadDeadline(time.Now().Add(3 * time.Second))
	var reply WResponse
	if err := pair.remote.ReadJSON(&reply); err != nil {
		t.Fatalf("expected writer-generated kick: %v", err)
	}
	if reply.Event != "kick" {
		t.Fatalf("expected kick from writer, got %q", reply.Event)
	}
}

// TestReadRejectsMessageWhenRevokedBetweenChecks 消息到达后紧邻再次校验令牌，
// 撤销后到达的消息不得被处理为业务事件。
func TestReadRejectsMessageWhenRevokedBetweenChecks(t *testing.T) {
	setupWSTestEnv(t)
	user, header := newTestIdentity(t, 91008)
	pair := newWSClientPair(t, header, user)

	// 注册一个测试专用事件处理器，若被误调用则置标志。
	var handled atomic.Bool
	RegisterMsg(EventHandlers{"test/read-reject": func(client *Client, req *WRequest) {
		handled.Store(true)
	}})
	t.Cleanup(func() { delete(routers, "test/read-reject") })

	// 先撤销，再发消息——消息到达时 read 循环顶部的校验可能已通过，
	// 必须在紧邻处理前再校验一次。
	if err := token.RevokeUser(context.Background(), user.App, user.Id); err != nil {
		t.Fatal(err)
	}
	_ = pair.remote.SetWriteDeadline(time.Now().Add(time.Second))
	if err := pair.remote.WriteJSON(WRequest{Event: "test/read-reject"}); err != nil {
		t.Fatal(err)
	}

	_ = pair.remote.SetReadDeadline(time.Now().Add(3 * time.Second))
	var reply WResponse
	if err := pair.remote.ReadJSON(&reply); err != nil {
		t.Fatalf("expected kick frame: %v", err)
	}
	if reply.Event != "kick" {
		t.Fatalf("expected kick event, got %q", reply.Event)
	}
	if handled.Load() {
		t.Fatal("handler must not run after revocation")
	}
}
