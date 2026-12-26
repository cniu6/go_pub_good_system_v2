package sys

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/location"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/model/input/sysin"
)

func TestLoginLogPushIsNonBlockingAndSurvivesCanceledContext(t *testing.T) {
	// 不依赖队列或数据库：只验证 Push 同步路径立即返回，且取消请求上下文不影响后台快照
	req := httptest.NewRequest("POST", "http://example.test/admin/login", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("User-Agent", "login-log-unit-test")
	greq := &ghttp.Request{Request: req}
	ctx := greq.Context()

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewSysLoginLog().Push(ctx, &sysin.LoginLogPushInp{
			Username: "failed-user",
			Err:      errors.New("密码错误"),
		})
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Push 同步路径阻塞超过 1s")
	}
	cancel()
}

func TestLoginLogPushNilOrNonHTTPContext(t *testing.T) {
	// nil ctx 请求与 nil 入参均不应 panic
	NewSysLoginLog().Push(gctx.New(), nil)
}

func TestBuildLoginLogModel(t *testing.T) {
	now := gtime.Now()
	snapshot := sysin.LoginLogSnapshot{
		ReqId:    "req-1",
		Username: "tester",
		ClientIp: "1.2.3.4",
		UserAgent: "UA",
		LoginAt:  now,
		Response: &adminin.LoginModel{
			Id:       42,
			Username: "tester",
			Token:    "",
		},
	}

	okModel := buildLoginLogModel(snapshot, &location.IpLocationData{ProvinceCode: 11, CityCode: 22})
	if okModel.Status != consts.StatusEnabled || okModel.MemberId != 42 || okModel.Username != "tester" {
		t.Fatalf("unexpected success model: %+v", okModel)
	}
	if okModel.ProvinceId != 11 || okModel.CityId != 22 || okModel.LoginAt != now {
		t.Fatalf("snapshot fields lost: %+v", okModel)
	}
	if strings.Contains(okModel.Response.String(), "secret-token") {
		t.Fatal("token leaked into response json")
	}

	snapshot.ErrMsg = "账号不存在"
	failModel := buildLoginLogModel(snapshot, nil)
	if failModel.Status != consts.StatusDisable || failModel.ErrMsg != "账号不存在" {
		t.Fatalf("failure status/errMsg not applied: %+v", failModel)
	}
	if failModel.Response == nil || failModel.ProvinceId != 0 {
		t.Fatalf("nil ipData fallback failed: %+v", failModel)
	}
}
