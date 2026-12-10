// Package tcp_test
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package tcp_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gctx"
	"hotgo/internal/library/network/tcp"
)

type TestMsgReq struct {
	Name string `json:"name"`
}

type TestMsgRes struct {
	tcp.ServerRes
	Message string `json:"message"`
}

type TestRPCMsgReq struct {
	Name string `json:"name"`
}

type TestRPCMsgRes struct {
	tcp.ServerRes
	Message string `json:"message"`
}

const tcpIntegrationTimeout = 10 * time.Second

type tcpTestServer struct {
	server     *tcp.Server
	address    string
	listenDone chan struct{}
	listenErr  error
	closeOnce  sync.Once
}

// reserveLoopbackAddr obtains an OS-assigned loopback port. The listener is
// closed immediately because HotGo's TCP server creates its own listener.
func reserveLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback address: %v", err)
	}
	address := ln.Addr().String()
	if err = ln.Close(); err != nil {
		t.Fatalf("release reserved loopback address: %v", err)
	}
	return address
}

func startTCPTestServer(t *testing.T, address string, msgReceived chan<- *TestMsgReq) *tcpTestServer {
	t.Helper()

	ts := &tcpTestServer{
		address:    address,
		listenDone: make(chan struct{}),
	}
	ts.server = tcp.NewServer(&tcp.ServerConfig{
		Name: "hotgo-acceptance",
		Addr: address,
	})
	ts.server.RegisterRouter(func(ctx context.Context, req *TestMsgReq) {
		conn := tcp.ConnFromCtx(ctx)
		if conn == nil {
			select {
			case msgReceived <- nil:
			default:
			}
			return
		}
		select {
		case msgReceived <- req:
		default:
		}
		res := &TestMsgRes{Message: fmt.Sprintf("你的名字：%v", req.Name)}
		res.SetCode()
		_ = conn.Send(ctx, res)
	})
	ts.server.RegisterRPCRouter(func(_ context.Context, req *TestRPCMsgReq) (*TestRPCMsgRes, error) {
		res := &TestRPCMsgRes{Message: fmt.Sprintf("你的名字：%v", req.Name)}
		res.SetCode()
		return res, nil
	})

	go func() {
		ts.listenErr = ts.server.Listen()
		close(ts.listenDone)
	}()
	return ts
}

// waitForListener dials until the production server accepts a connection; it
// does not use a fixed port and does not treat a sleep as readiness.
func (ts *tcpTestServer) waitForListener(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(tcpIntegrationTimeout)
	var lastErr error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", ts.address, time.Second)
		if err == nil {
			_ = conn.Close()
			return
		}
		lastErr = err
		select {
		case <-ts.listenDone:
			t.Fatalf("TCP server at %s stopped before accepting connections: %v", ts.address, ts.listenErr)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("TCP server at %s did not accept a connection within %s: %v", ts.address, tcpIntegrationTimeout, lastErr)
}

func (ts *tcpTestServer) Close() {
	ts.closeOnce.Do(func() {
		ts.server.Close()
		<-ts.listenDone
	})
}

func waitForClientConn(t *testing.T, client *tcp.Client) *tcp.Conn {
	t.Helper()

	deadline := time.Now().Add(tcpIntegrationTimeout)
	for time.Now().Before(deadline) {
		if conn := client.Conn(); conn != nil {
			return conn
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("TCP client did not establish a connection within %s", tcpIntegrationTimeout)
	return nil
}

// 一个基本的消息收发
func TestSendMsg(t *testing.T) {
	if os.Getenv("HOTGO_TCP_INTEGRATION") != "1" {
		t.Skip("set HOTGO_TCP_INTEGRATION=1 to run the TCP integration example")
	}

	msgReceived := make(chan *TestMsgReq, 1)
	pushResponse := make(chan *TestMsgRes, 1)
	ts := startTCPTestServer(t, reserveLoopbackAddr(t), msgReceived)
	defer ts.Close()
	ts.waitForListener(t)

	ctx := gctx.New()
	client := tcp.NewClient(&tcp.ClientConfig{
		Addr:            ts.address,
		Timeout:         tcpIntegrationTimeout,
		ConnectInterval: 100 * time.Millisecond,
		MaxConnectCount: 1,
	})
	client.RegisterRouter(func(_ context.Context, res *TestMsgRes) {
		select {
		case pushResponse <- res:
		default:
		}
	})
	defer client.Stop()

	if err := client.Start(); err != nil {
		t.Fatalf("start TCP client: %v", err)
	}
	conn := waitForClientConn(t, client)

	if err := conn.Send(ctx, &TestMsgReq{Name: "Tom"}); err != nil {
		t.Fatalf("send TCP message: %v", err)
	}
	select {
	case req := <-msgReceived:
		if req == nil {
			t.Fatal("server received a message without a connection context")
		}
		if req.Name != "Tom" {
			t.Fatalf("server received name = %q, want Tom", req.Name)
		}
	case <-time.After(tcpIntegrationTimeout):
		t.Fatal("timed out waiting for the server to receive the pushed message")
	}
	select {
	case res := <-pushResponse:
		if err := res.GetError(); err != nil {
			t.Errorf("push response error: %v", err)
		}
		if want := "你的名字：Tom"; res.Message != want {
			t.Errorf("push response message = %q, want %q", res.Message, want)
		}
	case <-time.After(tcpIntegrationTimeout):
		t.Fatal("timed out waiting for the push response")
	}

	var res TestRPCMsgRes
	if err := conn.RequestScan(ctx, &TestRPCMsgReq{Name: "Tony"}, &res); err != nil {
		t.Fatalf("RPC request failed: %v", err)
	}
	if err := res.GetError(); err != nil {
		t.Errorf("RPC response error: %v", err)
	}
	if want := "你的名字：Tony"; res.Message != want {
		t.Errorf("RPC response message = %q, want %q", res.Message, want)
	}
}
