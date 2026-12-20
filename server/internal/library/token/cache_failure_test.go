package token

import (
	"context"
	"errors"
	"testing"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache"
	"hotgo/internal/model"
)

// TestCacheReadFailureIsDistinguishableFromInvalidLogin 缓存读失败必须返回可重试错误，
// 不能伪装成“登录身份已失效”，否则调用方会把基础设施故障误当成凭据失效。
func TestCacheReadFailureIsDistinguishableFromInvalidLogin(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	user := &model.Identity{Id: 7401, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	failing := &loginReadCache{Adapter: store, failure: errors.New("cache unavailable")}
	cache.Instance().SetAdapter(failing)
	_, peekErr := PeekLoginUser(testRequest(header))
	_, parseErr := ParseLoginUser(testRequest(header))
	cache.Instance().SetAdapter(store)
	if peekErr == nil || parseErr == nil {
		t.Fatalf("cache failure must fail closed: peek=%v parse=%v", peekErr, parseErr)
	}
	if !IsUnavailable(peekErr) || !IsUnavailable(parseErr) {
		t.Fatalf("cache failure must be classified as unavailable: peek=%v parse=%v", peekErr, parseErr)
	}
	if IsUnavailable(errorLogin) {
		t.Fatal("invalid credentials must stay classified as invalid")
	}
	if _, peekErr = PeekLoginUser(testRequest(header)); peekErr != nil {
		t.Fatalf("valid token should work after cache recovers: %v", peekErr)
	}
}

type loginReadCache struct {
	gcache.Adapter
	failure error
}

func (c *loginReadCache) Get(ctx context.Context, key any) (*gvar.Var, error) {
	return nil, c.failure
}
