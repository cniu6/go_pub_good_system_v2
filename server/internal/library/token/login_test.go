package token

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache"
	"hotgo/internal/model"
)

type loginWriteCache struct {
	gcache.Adapter
	beforeSet func(context.Context, any, any) error
	afterSet  func(context.Context, any, any) error
}

func (c *loginWriteCache) Set(ctx context.Context, key, value any, ttl time.Duration) error {
	if c.beforeSet != nil {
		if err := c.beforeSet(ctx, key, value); err != nil {
			return err
		}
	}
	if err := c.Adapter.Set(ctx, key, value, ttl); err != nil {
		return err
	}
	if c.afterSet != nil {
		return c.afterSet(ctx, key, value)
	}
	return nil
}

func TestFailedSingleLoginPreparationAndCommit(t *testing.T) {
	for _, phase := range []string{"token", "session", "session-after-write", "epoch", "epoch-after-write"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			store := setupControlledCache(t)
			cfg := GetConfig()
			cfg.MultiLogin = false
			SetConfig(cfg)
			user := &model.Identity{Id: 7201, App: "admin"}
			previous, _, err := Login(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			epoch, err := currentEpoch(ctx, user.App, user.Id)
			if err != nil {
				t.Fatal(err)
			}
			epochKey := GetEpochKey(user.App, user.Id)
			sessionPrefix := GetSessionPrefix(user.App, user.Id)
			failure := errors.New("local cache write failure")
			wrapper := &loginWriteCache{Adapter: store}
			wrapper.beforeSet = func(_ context.Context, key, _ any) error {
				name := fmt.Sprint(key)
				if phase == "token" && strings.HasPrefix(name, "token:admin:") ||
					phase == "session" && strings.HasPrefix(name, sessionPrefix) ||
					phase == "epoch" && name == epochKey {
					return failure
				}
				return nil
			}
			wrapper.afterSet = func(_ context.Context, key, _ any) error {
				name := fmt.Sprint(key)
				if phase == "session-after-write" && strings.HasPrefix(name, sessionPrefix) ||
					phase == "epoch-after-write" && name == epochKey {
					return failure
				}
				return nil
			}
			cache.Instance().SetAdapter(wrapper)
			if header, _, err := Login(ctx, user); err == nil || header != "" {
				t.Fatalf("failed login returned a credential: header=%q err=%v", header, err)
			}
			cache.Instance().SetAdapter(store)
			got, err := currentEpoch(ctx, user.App, user.Id)
			if err != nil {
				t.Fatal(err)
			}
			_, previousErr := PeekLoginUser(testRequest(previous))
			if phase == "epoch-after-write" {
				// 提交已生效但响应丢失时不能恢复旧世代，以免复活撤销的会话。
				if got == epoch || previousErr == nil {
					t.Fatal("ambiguous commit restored the previous login generation")
				}
			} else if got != epoch || previousErr != nil {
				t.Fatalf("failed preparation changed the previous session: epoch=%q want=%q err=%v", got, epoch, previousErr)
			}
			keys, err := store.Keys(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var tokens, sessions int
			for _, key := range keys {
				name := fmt.Sprint(key)
				if strings.HasPrefix(name, "token:admin:") {
					tokens++
				}
				if strings.HasPrefix(name, sessionPrefix) {
					sessions++
				}
			}
			if tokens != 1 || sessions != 1 {
				t.Fatalf("failed login left staged data: tokens=%d sessions=%d", tokens, sessions)
			}
		})
	}
}

func TestSessionListDoesNotDeletePendingLogin(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	cfg := GetConfig()
	cfg.MultiLogin = false
	SetConfig(cfg)
	user := &model.Identity{Id: 7202, App: "admin"}
	previous, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	wrapper := &loginWriteCache{Adapter: store}
	wrapper.afterSet = func(ctx context.Context, key, _ any) error {
		if !strings.HasPrefix(fmt.Sprint(key), GetSessionPrefix(user.App, user.Id)) {
			return nil
		}
		listed = true
		list, err := ListSessions(ctx, user.App, user.Id, previous)
		if err != nil {
			return err
		}
		if len(list) != 1 || !list[0].Current {
			return fmt.Errorf("pending login changed visible sessions: %+v", list)
		}
		return nil
	}
	cache.Instance().SetAdapter(wrapper)
	latest, _, err := Login(ctx, user)
	cache.Instance().SetAdapter(store)
	if err != nil {
		t.Fatal(err)
	}
	if !listed {
		t.Fatal("session list did not run during login preparation")
	}
	if _, err := PeekLoginUser(testRequest(latest)); err != nil {
		t.Fatalf("listing deleted a pending login: %v", err)
	}
	if _, err := PeekLoginUser(testRequest(previous)); err == nil {
		t.Fatal("successful single login did not invalidate the previous session")
	}
	list, err := ListSessions(ctx, user.App, user.Id, latest)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("new device missing after login: list=%+v err=%v", list, err)
	}
}
