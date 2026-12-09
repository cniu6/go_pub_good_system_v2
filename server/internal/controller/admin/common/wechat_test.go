package common

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gogf/gf/v2/net/ghttp"
	"hotgo/api/admin/common"
	_ "hotgo/internal/logic/common"
	"hotgo/internal/model/input/commonin"
	"hotgo/internal/service"
)

type authorizeTestService struct {
	service.ICommonWechat
	authorization string
	err           error
}

func (s *authorizeTestService) Authorize(_ context.Context, in *commonin.WechatAuthorizeInp) (*commonin.WechatAuthorizeModel, error) {
	s.authorization = in.Authorization
	if s.err != nil {
		return nil, s.err
	}
	return &commonin.WechatAuthorizeModel{Url: "https://example.test/oauth"}, nil
}

func TestWechatAuthorizeReturnsURLWithHeaderCredentials(t *testing.T) {
	previous := service.CommonWechat()
	t.Cleanup(func() { service.RegisterCommonWechat(previous) })
	stub := &authorizeTestService{}
	service.RegisterCommonWechat(stub)
	r := &ghttp.Request{Request: httptest.NewRequest("GET", "http://example.test/admin/wechat/authorize?authorization=query-value", nil)}
	r.Header.Set("Authorization", "Bearer local-header-credential")
	req := &common.WechatAuthorizeReq{WechatAuthorizeInp: commonin.WechatAuthorizeInp{
		Type: "openId", SyncRedirect: "/panel/", Authorization: "body-value",
	}}
	res, err := Wechat.Authorize(r.Context(), req)
	if err != nil || res == nil || res.Url != "https://example.test/oauth" {
		t.Fatalf("authorize result=%+v err=%v", res, err)
	}
	if stub.authorization != "local-header-credential" {
		t.Fatal("controller did not use request-header credentials")
	}
	data, err := json.Marshal(res)
	if err != nil || strings.Contains(string(data), "credential") || strings.Contains(string(data), "body-value") {
		t.Fatalf("authorization response leaked credentials: err=%v", err)
	}
	stub.err = errors.New("local authorization failure")
	if res, err = Wechat.Authorize(r.Context(), req); res != nil || !errors.Is(err, stub.err) {
		t.Fatalf("service error not propagated: res=%+v err=%v", res, err)
	}
}
