package sys

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/consts"
	_ "hotgo/internal/logic/admin" // 触发默认 AdminMember/AdminRole 服务注册
	"hotgo/internal/model"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
)

// 说明：数据库事务写入、缓存世代撤销和集群发布依赖真实 DB/缓存，本测试不连接。
// 这里固化无数据库也能验证的合法/非法配置、默认值回退与权限决策。

type loginModeTestMember struct {
	service.IAdminMember
	superIds map[int64]bool
}

func (m *loginModeTestMember) VerifySuperId(_ context.Context, id int64) bool {
	return m.superIds[id]
}

func (m *loginModeTestMember) FilterAuthModel(_ context.Context, _ int64) *gdb.Model {
	return nil
}

func loginModeTestCtx(userId int64) context.Context {
	if userId <= 0 {
		return context.Background()
	}
	return context.WithValue(context.Background(), consts.ContextHTTPKey, &model.Context{
		User: &model.Identity{Id: userId, RoleId: 1, RoleKey: "test"},
	})
}

func TestNormalizeLoginMode(t *testing.T) {
	cases := []struct {
		in   interface{}
		want int
		ok   bool
	}{
		{1, 1, true},
		{2, 2, true},
		{int64(1), 1, true},
		{"1", 1, true},
		{"2", 2, true},
		{true, 1, true},
		{false, 2, true},
		{0, 0, false},
		{3, 0, false},
		{"yes", 0, false},
		{nil, 0, false},
	}
	for _, c := range cases {
		got, err := normalizeLoginMode(c.in)
		if c.ok {
			if err != nil || got != c.want {
				t.Fatalf("normalizeLoginMode(%v) = %d, %v, want %d, nil", c.in, got, err, c.want)
			}
		} else if err == nil {
			t.Fatalf("normalizeLoginMode(%v) = %d, nil, want error", c.in, got)
		}
	}
}

func TestNormalizeLoginModeFromJSONRequest(t *testing.T) {
	// 真实 HTTP 请求经 g.Map 反序列化后数字是 float64。
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"group":"login","list":{"loginMultiLogin":1}}`, 1},
		{`{"group":"login","list":{"loginMultiLogin":2}}`, 2},
	} {
		var in sysin.UpdateConfigInp
		if err := json.Unmarshal([]byte(tc.body), &in); err != nil {
			t.Fatal(err)
		}
		if _, ok := in.List[loginMultiLoginKey].(float64); !ok {
			t.Fatalf("json number type = %T, want float64", in.List[loginMultiLoginKey])
		}
		got, err := normalizeLoginMode(in.List[loginMultiLoginKey])
		if err != nil || got != tc.want {
			t.Fatalf("normalizeLoginMode(%v) = %d, %v, want %d, nil", in.List[loginMultiLoginKey], got, err, tc.want)
		}
	}

	got, err := normalizeLoginMode(json.Number("2"))
	if err != nil || got != 2 {
		t.Fatalf("normalizeLoginMode(json.Number) = %d, %v, want 2, nil", got, err)
	}
}

func TestIsMissingLoginModeValue(t *testing.T) {
	if !isMissingLoginModeValue(sql.ErrNoRows, nil) {
		t.Fatal("ErrNoRows must be treated as missing")
	}
	if !isMissingLoginModeValue(nil, nil) {
		t.Fatal("nil Value must be treated as missing")
	}
	if !isMissingLoginModeValue(nil, gvar.New(nil)) {
		t.Fatal("nil Var must be treated as missing")
	}
	if isMissingLoginModeValue(nil, gvar.New("")) {
		t.Fatal("empty string is an invalid stored value, not a missing row")
	}
	if isMissingLoginModeValue(nil, gvar.New("1")) {
		t.Fatal("stored value must not be treated as missing")
	}
}

func TestLoginModeFromBoolAndRevokeDecision(t *testing.T) {
	if got := loginModeFromBool(true); got != 1 {
		t.Fatalf("loginModeFromBool(true) = %d, want 1", got)
	}
	if got := loginModeFromBool(false); got != 2 {
		t.Fatalf("loginModeFromBool(false) = %d, want 2", got)
	}
	if !loginModeNeedsRevoke(1, 2) {
		t.Fatal("mode change must revoke old sessions")
	}
	if loginModeNeedsRevoke(1, 1) || loginModeNeedsRevoke(2, 2) {
		t.Fatal("same mode must not force re-login")
	}
}

func TestLoginModeDefaultFromYAML(t *testing.T) {
	cfg := g.Cfg()
	original := cfg.GetAdapter()
	t.Cleanup(func() { cfg.SetAdapter(original) })

	for _, tc := range []struct {
		yaml string
		want int
	}{
		{"token:\n  multiLogin: true\n", 1},
		{"token:\n  multiLogin: false\n", 2},
		{"token:\n  expires: 3600\n", 1},
	} {
		adapter, err := gcfg.NewAdapterContent(tc.yaml)
		if err != nil {
			t.Fatal(err)
		}
		cfg.SetAdapter(adapter)
		if got := loginModeDefault(context.Background()); got != tc.want {
			t.Fatalf("loginModeDefault(%q) = %d, want %d", tc.yaml, got, tc.want)
		}
	}
}

func TestCanChangeLoginMode(t *testing.T) {
	old := service.AdminMember()
	service.RegisterAdminMember(&loginModeTestMember{superIds: map[int64]bool{7: true}})
	t.Cleanup(func() { service.RegisterAdminMember(old) })

	if canChangeLoginMode(loginModeTestCtx(0)) {
		t.Fatal("missing identity must not be treated as super admin")
	}
	if canChangeLoginMode(loginModeTestCtx(8)) {
		t.Fatal("ordinary admin must not change login mode")
	}
	if !canChangeLoginMode(loginModeTestCtx(7)) {
		t.Fatal("super admin must be allowed to change login mode")
	}
}

func TestLoginModePendingJSONRoundTrip(t *testing.T) {
	pending := &loginModePending{Epoch: "epoch-1", Mode: 2, OperatorId: 7}
	got := mustPendingJSON(pending)
	var decoded loginModePending
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != *pending {
		t.Fatalf("pending round trip = %+v, want %+v", decoded, *pending)
	}
	if empty := mustPendingJSON(&loginModePending{}); empty == "" {
		t.Fatal("pending JSON must never be empty")
	}
}

func TestNewPolicyEpochIsUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 32; i++ {
		epoch, err := newPolicyEpoch()
		if err != nil || epoch == "" {
			t.Fatalf("newPolicyEpoch = %q, %v", epoch, err)
		}
		if seen[epoch] {
			t.Fatal("duplicate policy epoch")
		}
		seen[epoch] = true
	}
}
