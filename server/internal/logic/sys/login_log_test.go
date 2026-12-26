package sys

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/encoding/gjson"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/consts"
	"hotgo/internal/library/contexts"
	"hotgo/internal/library/location"
	"hotgo/internal/model"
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
		ReqId:      "req-1",
		Username:   "tester",
		ClientIp:   "1.2.3.4",
		UserAgent:  "UA",
		Url:        "/admin/site/accountLogin",
		Method:     "POST",
		PostData:   gjson.New(map[string]any{"username": "tester", "password": "******"}),
		HeaderData: gjson.New(map[string]any{"Content-Type": "application/json"}),
		ErrorCode:  0,
		LoginAt:    now,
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
	if okModel.Url != "/admin/site/accountLogin" || okModel.Method != "POST" || okModel.ErrorCode != 0 {
		t.Fatalf("request context fields not applied: %+v", okModel)
	}
	if okModel.PostData == nil || okModel.PostData.Get("password").String() != "******" || okModel.PostData.Get("username").String() != "tester" {
		t.Fatalf("postData not preserved/redacted: %v", okModel.PostData)
	}
	if okModel.HeaderData == nil || okModel.HeaderData.Get("Content-Type").String() != "application/json" {
		t.Fatalf("headerData not applied: %v", okModel.HeaderData)
	}
	if strings.Contains(okModel.Response.String(), "secret-token") {
		t.Fatal("token leaked into response json")
	}

	snapshot.ErrMsg = "账号不存在"
	snapshot.ErrorCode = -1
	failModel := buildLoginLogModel(snapshot, nil)
	if failModel.Status != consts.StatusDisable || failModel.ErrMsg != "账号不存在" || failModel.ErrorCode != -1 {
		t.Fatalf("failure status/errMsg/errorCode not applied: %+v", failModel)
	}
	if failModel.Response == nil || failModel.ProvinceId != 0 {
		t.Fatalf("nil ipData fallback failed: %+v", failModel)
	}

	// nil PostData/HeaderData 兜底为非空 JSON，避免 JSON 列写入失败
	emptyModel := buildLoginLogModel(sysin.LoginLogSnapshot{}, nil)
	if emptyModel.PostData == nil || emptyModel.PostData.IsNil() || emptyModel.HeaderData == nil || emptyModel.HeaderData.IsNil() {
		t.Fatalf("nil json fallback failed: %+v", emptyModel)
	}
}

func TestLoginLogSnapshotRedactsSensitiveContext(t *testing.T) {
	req := httptest.NewRequest("POST", "http://example.test/admin/site/accountLogin", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Cookie", "session=secret-cookie")
	req.Header.Set("Sec-WebSocket-Protocol", "ws-secret")
	req.Header.Set("X-Custom-Trace", "trace-123")

	greq := &ghttp.Request{Request: req}
	body := gjson.New(`{"username":"tester","password":"aes-ciphertext","mobile":"13800001111","nested":{"captcha":"1234"},"remark":"ok"}`)
	contexts.Init(greq, &model.Context{Data: g.Map{"request.body": body}})
	ctx := greq.Context()

	gotPost := loginLogPostData(ctx)
	postStr := gotPost.String()
	for _, leaked := range []string{"aes-ciphertext", "13800001111", "1234"} {
		if strings.Contains(postStr, leaked) {
			t.Fatalf("sensitive value %q leaked in postData: %s", leaked, postStr)
		}
	}
	if gotPost.Get("password").String() != "******" || gotPost.Get("mobile").String() != "******" || gotPost.Get("nested.captcha").String() != "******" {
		t.Fatalf("sensitive keys not masked: %s", postStr)
	}
	if gotPost.Get("username").String() != "tester" || gotPost.Get("remark").String() != "ok" {
		t.Fatalf("non-sensitive fields lost: %s", postStr)
	}
	// 不得污染原始 context 中的 request.body
	if body.Get("password").String() != "aes-ciphertext" || body.Get("mobile").String() != "13800001111" {
		t.Fatalf("original context request.body was mutated: %s", body.String())
	}

	gotHeader := loginLogHeaderData(greq).String()
	for _, leaked := range []string{"secret-token", "secret-cookie", "ws-secret"} {
		if strings.Contains(gotHeader, leaked) {
			t.Fatalf("sensitive header value %q leaked: %s", leaked, gotHeader)
		}
	}
	if !strings.Contains(gotHeader, "trace-123") || !strings.Contains(gotHeader, "application/json") {
		t.Fatalf("normal headers missing: %s", gotHeader)
	}

	// 无 request.body 上下文时返回默认空对象而非 nil
	emptyPost := loginLogPostData(context.Background())
	if emptyPost == nil || emptyPost.IsNil() || emptyPost.String() != consts.NilJsonToString {
		t.Fatalf("fallback postData unexpected: %v", emptyPost)
	}
}

func TestLoginLogErrorCode(t *testing.T) {
	if got := loginLogErrorCode(nil); got != 0 {
		t.Fatalf("nil err code = %d, want 0", got)
	}
	if got := loginLogErrorCode(errors.New("用户名或密码错误")); got != -1 {
		t.Fatalf("plain error code = %d, want -1", got)
	}
	if got := loginLogErrorCode(gerror.WrapCode(gcode.New(4001, "账户锁定", nil), errors.New("too many"))); got != 4001 {
		t.Fatalf("wrapped coded err code = %d, want 4001", got)
	}
}
