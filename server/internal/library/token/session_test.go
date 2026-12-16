package token

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"hotgo/internal/model"
)

func TestRevocationSurvivesMissingDeviceIndex(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	user := &model.Identity{Id: 7101, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := parseToken(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Remove(ctx, GetSessionKey(user.App, user.Id, claims.ID)); err != nil {
		t.Fatal(err)
	}
	if err = RevokeUser(ctx, user.App, user.Id); err != nil {
		t.Fatal(err)
	}
	if _, err = ParseLoginUser(testRequest(header)); err == nil {
		t.Fatal("missing device index allowed a revoked user's token")
	}
}

func TestConcurrentLoginsHaveIndependentDeviceIdentifiers(t *testing.T) {
	ctx := context.Background()
	setupControlledCache(t)
	user := &model.Identity{Id: 7102, App: "admin"}
	const count = 16
	tokens := make(chan string, count)
	errors := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			header, _, err := Login(ctx, user)
			if err != nil {
				errors <- err
				return
			}
			tokens <- header
		}()
	}
	wg.Wait()
	close(errors)
	close(tokens)
	for err := range errors {
		t.Fatal(err)
	}
	list, err := ListSessions(ctx, user.App, user.Id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != count {
		t.Fatalf("sessions=%d, want %d", len(list), count)
	}
	encoded, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"token"`) || strings.Contains(string(encoded), `"authKey"`) {
		t.Fatal("device response exposes credential fields")
	}
	seen := make(map[string]bool, count)
	for _, item := range list {
		if item.SessionId == "" || seen[item.SessionId] {
			t.Fatal("missing or duplicate session identifier")
		}
		seen[item.SessionId] = true
	}
	for header := range tokens {
		if strings.Contains(string(encoded), header) {
			t.Fatal("device response contains a JWT")
		}
	}
}

func TestSingleLoginAndModeRevocation(t *testing.T) {
	ctx := context.Background()
	setupControlledCache(t)
	cfg := GetConfig()
	cfg.MultiLogin = false
	SetConfig(cfg)
	user := &model.Identity{Id: 7103, App: "admin"}
	first, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("different logins have the same JWT")
	}
	if _, err = PeekLoginUser(testRequest(first)); err == nil {
		t.Fatal("old single-device login still valid")
	}
	if _, err = PeekLoginUser(testRequest(second)); err != nil {
		t.Fatal(err)
	}
	if err = RevokeAll(ctx, user.App); err != nil {
		t.Fatal(err)
	}
	cfg.MultiLogin = true
	SetConfig(cfg)
	if _, err = PeekLoginUser(testRequest(first)); err == nil {
		t.Fatal("mode switch revived the first token")
	}
	if _, err = PeekLoginUser(testRequest(second)); err == nil {
		t.Fatal("mode switch did not revoke the second token")
	}
}

func TestLegacyAndUnlimitedTokensHavePersistentRevocation(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "unlimited"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := setupControlledCache(t)
			cfg := GetConfig()
			cfg.MaxRefreshTimes = -1
			SetConfig(cfg)
			user := &model.Identity{Id: 7104, App: "admin"}
			header, _, err := Login(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			if legacy {
				header, err = jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{Identity: user}).SignedString([]byte(cfg.SecretKey))
				if err != nil {
					t.Fatal(err)
				}
				if err = store.Set(ctx, GetTokenKey(user.App, GetAuthKey(header)), &Token{ExpireAt: time.Now().Add(time.Hour).Unix()}, time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			if err = Logout(testRequest(header)); err != nil {
				t.Fatal(err)
			}
			ttl, err := store.GetExpire(ctx, GetRevokedKey(user.App, GetAuthKey(header)))
			if err != nil || ttl != 0 {
				t.Fatalf("unbounded token tombstone TTL=%v, err=%v", ttl, err)
			}
			if err = store.Set(ctx, GetTokenKey(user.App, GetAuthKey(header)), &Token{ExpireAt: time.Now().Add(24 * time.Hour).Unix()}, 24*time.Hour); err != nil {
				t.Fatal(err)
			}
			store.advance(2 * time.Hour)
			if _, err = ParseLoginUser(testRequest(header)); err == nil {
				t.Fatal("legacy/unlimited token was resurrected")
			}
		})
	}
}

func TestSessionKickCannotCrossMemberBoundary(t *testing.T) {
	ctx := context.Background()
	setupControlledCache(t)
	user := &model.Identity{Id: 7105, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := parseToken(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	if err = KickSession(ctx, user.App, user.Id+1, claims.ID, ""); err == nil {
		t.Fatal("cross-account device kick succeeded")
	}
	if _, err = PeekLoginUser(testRequest(header)); err != nil {
		t.Fatal("cross-account attempt revoked victim token")
	}
}

func TestMalformedSignedIdentityIsRejected(t *testing.T) {
	setupControlledCache(t)
	cfg := GetConfig()
	for _, claims := range []Claims{{}, {Identity: &model.Identity{Id: 1}}, {Identity: &model.Identity{App: "admin"}}} {
		header, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.SecretKey))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ParseLoginUser(testRequest(header)); err == nil {
			t.Fatal("incomplete identity was accepted")
		}
	}
}

func TestConfigSnapshotCannotMutateLiveConfig(t *testing.T) {
	setupControlledCache(t)
	original := GetConfig()
	copy := GetConfig()
	copy.SecretKey = "changed"
	if GetConfig().SecretKey != original.SecretKey {
		t.Fatal("GetConfig exposes the mutable live config")
	}
	SetConfig(copy)
	copy.SecretKey = "changed-again"
	if GetConfig().SecretKey != "changed" {
		t.Fatal("SetConfig retained caller's mutable pointer")
	}
}

func TestSingleDeviceSessionIsVisible(t *testing.T) {
	setupControlledCache(t)
	cfg := GetConfig()
	cfg.MultiLogin = false
	SetConfig(cfg)
	ctx := context.Background()
	user := &model.Identity{Id: 7106, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ListSessions(ctx, user.App, user.Id, header)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("single device session missing: list=%+v err=%v", list, err)
	}
}

func TestLegacySessionRecordRemainsUsable(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	cfg := GetConfig()
	user := &model.Identity{Id: 7107, App: "admin"}
	claims := Claims{Identity: user, RegisteredClaims: jwt.RegisteredClaims{ID: "legacy-device"}}
	header, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.SecretKey))
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour).Unix()
	legacyToken := &Token{ExpireAt: expiry, LoginAt: time.Now().Unix()}
	if err = store.Set(ctx, GetTokenKey(user.App, GetAuthKey(header)), legacyToken, time.Hour); err != nil {
		t.Fatal(err)
	}
	oldIndex := []*legacySessionRecord{{Token: header, LoginAt: legacyToken.LoginAt, ExpireAt: expiry}}
	if err = store.Set(ctx, GetLegacySessionKey(user.App, user.Id), oldIndex, time.Hour); err != nil {
		t.Fatal(err)
	}
	list, err := ListSessions(ctx, user.App, user.Id, header)
	if err != nil || len(list) != 1 || list[0].SessionId != claims.ID {
		t.Fatalf("legacy device migration failed: list=%+v err=%v", list, err)
	}
	if _, err = PeekLoginUser(testRequest(header)); err != nil {
		t.Fatal("listing devices invalidated a legacy session")
	}
	if err = KickSession(ctx, user.App, user.Id, claims.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = PeekLoginUser(testRequest(header)); err == nil {
		t.Fatal("legacy session survived device kick")
	}
}

func TestPeekDoesNotMutateMemoryToken(t *testing.T) {
	ctx := context.Background()
	store := setupControlledCache(t)
	user := &model.Identity{Id: 7108, App: "admin"}
	header, _, err := Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	cached := &Token{ExpireAt: time.Now().Add(time.Hour).Unix()}
	if err := store.Set(ctx, GetTokenKey(user.App, GetAuthKey(header)), cached, time.Hour); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := PeekLoginUser(testRequest(header))
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	if cached.SessionId != "" || cached.HardExpireAt != 0 {
		t.Fatal("read-only validation mutated the shared cache entry")
	}
}

func TestSignedLifetimeCannotOverflow(t *testing.T) {
	for _, cfg := range []model.TokenConfig{
		{Expires: 0}, {Expires: -1}, {Expires: 1 << 62},
		{Expires: 3600, AutoRefresh: true, MaxRefreshTimes: 1 << 62},
	} {
		if _, err := maxTokenLifetime(&cfg); err == nil {
			t.Fatalf("invalid lifetime accepted: %+v", cfg)
		}
	}
	lifetime, err := maxTokenLifetime(&model.TokenConfig{Expires: 3600, AutoRefresh: true, MaxRefreshTimes: 3})
	if err != nil || lifetime != 4*time.Hour {
		t.Fatalf("lifetime=%v err=%v", lifetime, err)
	}
}

func TestApplyGlobalEpochIsMonotonic(t *testing.T) {
	ctx := context.Background()
	setupControlledCache(t)
	app := "admin"
	newEpoch, err := newPolicyEpochForTest()
	if err != nil {
		t.Fatal(err)
	}
	if err = ApplyGlobalEpoch(ctx, app, newEpoch); err != nil {
		t.Fatal(err)
	}
	if !GlobalEpochMatches(ctx, app, newEpoch) {
		t.Fatal("new epoch was not published")
	}
	// 旧任务不能回退已推进的世代。
	if err = ApplyGlobalEpoch(ctx, app, "0000000000000000-0000000000000000"); err == nil {
		t.Fatal("stale task overwrote a newer global epoch")
	}
	if !GlobalEpochMatches(ctx, app, newEpoch) {
		t.Fatal("stale task changed the active global epoch")
	}
	// 重复发布同一世代幂等。
	if err = ApplyGlobalEpoch(ctx, app, newEpoch); err != nil {
		t.Fatalf("reapplying the same epoch should be idempotent: %v", err)
	}
	if !GlobalEpochMatches(ctx, app, newEpoch) {
		t.Fatal("idempotent reapply changed the epoch")
	}
}

func TestApplyGlobalEpochSupportsSequentialChanges(t *testing.T) {
	ctx := context.Background()
	setupControlledCache(t)
	app := "admin"
	prev, err := newPolicyEpochForTest()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		next, err := newPolicyEpochForTest()
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		if err = ApplyGlobalEpoch(ctx, app, next); err != nil {
			t.Fatalf("sequential epoch %d was rejected: %v", i, err)
		}
		if !GlobalEpochMatches(ctx, app, next) {
			t.Fatalf("epoch %d was not published", i)
		}
		if err = ApplyGlobalEpoch(ctx, app, prev); err == nil {
			t.Fatal("old epoch revived after a newer one was published")
		}
		prev = next
	}
}

func newPolicyEpochForTest() (string, error) {
	buf := make([]byte, 8)
	if _, err := crand.Read(buf); err != nil {
		return "", err
	}
	return fmt.Sprintf("%016x-%s", uint64(time.Now().UnixNano()), hex.EncodeToString(buf)), nil
}
