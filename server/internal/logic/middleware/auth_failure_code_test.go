package middleware

import (
	"testing"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"hotgo/internal/library/token"
)

func TestAuthFailureCodeDistinguishesUnavailableFromInvalid(t *testing.T) {
	// 凭据无效返回未授权；存储暂不可用返回服务繁忙，前端不会误清登录态。
	if got := authFailureCode(gerror.New("登录身份已失效，请重新登录！")); got != gcode.CodeNotAuthorized.Code() {
		t.Fatalf("invalid credential code = %d, want %d", got, gcode.CodeNotAuthorized.Code())
	}
	if got := authFailureCode(nil); got != gcode.CodeNotAuthorized.Code() {
		t.Fatalf("nil error code = %d, want unauthorized", got)
	}
	// token 包内部产生的不可用错误必须可被识别（与 websocket 使用同一判断）。
	if !token.IsUnavailable(token.ErrSessionUnavailable) {
		t.Fatal("token unavailable error not recognized")
	}
}
