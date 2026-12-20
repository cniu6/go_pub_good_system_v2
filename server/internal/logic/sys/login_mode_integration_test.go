package sys

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/token"
	"hotgo/internal/model"
	"hotgo/internal/service"
)

const loginModeDBPrefix = "hotgo_policy_acceptance"

// loginModeIntegrationDB 只在显式开启时连接专用 loopback 数据库，绝不触碰业务库。
func loginModeIntegrationDB(t *testing.T) {
	t.Helper()
	if os.Getenv("HOTGO_LOGINMODE_INTEGRATION") != "1" {
		t.Skip("set HOTGO_LOGINMODE_INTEGRATION=1 with HOTGO_LOGINMODE_DSN to a dedicated loopback DB")
	}
	dsn := os.Getenv("HOTGO_LOGINMODE_DSN")
	parts := strings.SplitN(dsn, ":", 2)
	if len(parts) != 2 {
		t.Fatal("HOTGO_LOGINMODE_DSN must start with mysql:/pgsql:")
	}
	scheme := strings.ToLower(parts[0])
	if scheme != "mysql" && scheme != "pgsql" && scheme != "postgres" {
		t.Fatalf("unsupported DSN scheme %q", scheme)
	}
	if err := gdb.SetConfig(gdb.Config{
		gdb.DefaultGroupName: gdb.ConfigGroup{
			gdb.ConfigNode{Type: scheme, Link: dsn, Prefix: "hg_"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	dbCfg := g.DB().GetConfig()
	if dbCfg.Name != loginModeDBPrefix {
		t.Fatalf("integration DB must be %q, got %q", loginModeDBPrefix, dbCfg.Name)
	}
	if ip := net.ParseIP(dbCfg.Host); ip == nil || !ip.IsLoopback() {
		t.Fatal("integration DB host must be a loopback IP")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := g.DB().Exec(ctx, "SELECT 1"); err != nil {
		t.Fatalf("database probe failed: %v", err)
	}
}

// TestLoginModeRollbackAndPendingCompensation 验证提交前失败（回滚）不撤销会话，
// 提交后缓存发布失败留下 durable pending，可通过后续 reconcile 补偿。
func TestLoginModeRollbackAndPendingCompensation(t *testing.T) {
	loginModeIntegrationDB(t)
	ctx := context.Background()

	// 离线内存缓存，避免连接真实 Redis；DB 仅用专用库。
	cfg := g.Cfg()
	oldCfg := cfg.GetAdapter()
	oldCache := cache.Instance()
	oldToken := token.GetConfig()
	content, err := gcfg.NewAdapterContent("cache:\n  adapter: memory\nsystem:\n  isCluster: false\ntoken:\n  multiLogin: true\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(content)
	if err = cache.SetAdapter(ctx); err != nil {
		t.Fatal(err)
	}
	token.SetConfig(&model.TokenConfig{
		SecretKey: "login-mode-test-key", Expires: 3600, MultiLogin: true,
	})
	t.Cleanup(func() {
		token.SetConfig(oldToken)
		cache.Instance().SetAdapter(oldCache.GetAdapter())
		cfg.SetAdapter(oldCfg)
	})

	// 准备超级管理员身份与 sys_config 模式行。
	adminCtx := context.WithValue(ctx, consts.ContextHTTPKey, &model.Context{
		User: &model.Identity{Id: 99001, App: consts.AppAdmin, RoleKey: consts.SuperRoleKey},
	})
	oldMember := service.AdminMember()
	service.RegisterAdminMember(&loginModeTestMember{superIds: map[int64]bool{99001: true}})
	t.Cleanup(func() { service.RegisterAdminMember(oldMember) })

	cols := dao.SysConfig.Columns()
	t.Cleanup(func() {
		_, _ = dao.SysConfig.Ctx(ctx).Where(cols.Group, "login").Where(cols.Key, loginMultiLoginKey).Delete()
		_, _ = dao.SysConfig.Ctx(ctx).Where(cols.Group, loginPolicyGroup).Where(cols.Key, loginPolicyPendingKey).Delete()
	})
	_, err = dao.SysConfig.Ctx(ctx).Data(g.Map{
		cols.Group: "login", cols.Name: "多端登录开关", cols.Type: consts.ConfigTypeInt,
		cols.Key: loginMultiLoginKey, cols.Value: "1", cols.DefaultValue: "1",
		cols.Status: consts.StatusEnabled,
	}).Insert()
	if err != nil {
		t.Fatalf("seed login config: %v", err)
	}

	// 有效登录令牌。
	user := &model.Identity{Id: 99002, App: consts.AppAdmin}
	header, _, err := token.Login(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = token.PeekLoginUser(loginModeTestRequest(header)); err != nil {
		t.Fatalf("initial token invalid: %v", err)
	}

	s := NewSysConfig()
	// 失败场景：事务内部报错回滚，pending 不落库，令牌仍有效。
	err = dao.SysConfig.Transaction(ctx, func(txCtx context.Context, _ gdb.TX) error {
		if _, err := s.saveLoginMode(txCtx, 2); err != nil {
			return err
		}
		if _, err := stageLoginModeRevoke(txCtx, true, 2); err != nil {
			return err
		}
		return gerrorNewForTest("forced rollback")
	})
	if err == nil {
		t.Fatal("forced rollback should fail")
	}
	pending, err := readLoginModePending(ctx, false)
	if err != nil || pending != nil {
		t.Fatalf("rollback left pending=%+v err=%v", pending, err)
	}
	if _, err = token.PeekLoginUser(loginModeTestRequest(header)); err != nil {
		t.Fatalf("rollback revoked a valid session: %v", err)
	}

	// 提交场景：pending 落库并成功发布后，响应应明确表示没有待补偿撤销。
	revocationPending, err := s.UpdateLoginMode(adminCtx, false)
	if err != nil || revocationPending {
		t.Fatalf("UpdateLoginMode: revocationPending=%v err=%v", revocationPending, err)
	}
	if _, err = token.PeekLoginUser(loginModeTestRequest(header)); err == nil {
		t.Fatal("committed mode change did not revoke old token")
	}
	pending, err = readLoginModePending(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if pending != nil {
		t.Fatalf("pending row was not cleared after successful reconcile: %+v", pending)
	}

	// 复核场景：先遗留 durable pending，再重复保存相同模式；仍须执行补偿并报告真实状态。
	header, _, err = token.Login(ctx, user)
	if err != nil {
		t.Fatalf("create session for pending retry: %v", err)
	}
	if err = dao.SysConfig.Transaction(ctx, func(txCtx context.Context, _ gdb.TX) error {
		_, stageErr := stageLoginModeRevoke(txCtx, true, loginModeFromBool(false))
		return stageErr
	}); err != nil {
		t.Fatalf("stage pending retry: %v", err)
	}
	revocationPending, err = s.UpdateLoginMode(adminCtx, false)
	if err != nil || revocationPending {
		t.Fatalf("same-mode retry: revocationPending=%v err=%v", revocationPending, err)
	}
	if _, err = token.PeekLoginUser(loginModeTestRequest(header)); err == nil {
		t.Fatal("same-mode retry left the old session valid")
	}
	pending, err = readLoginModePending(ctx, false)
	if err != nil || pending != nil {
		t.Fatalf("same-mode retry left pending=%+v err=%v", pending, err)
	}
}

type forcedRollbackError struct{ msg string }

func (e *forcedRollbackError) Error() string { return e.msg }

func gerrorNewForTest(msg string) error { return &forcedRollbackError{msg: msg} }

func loginModeTestRequest(header string) *ghttp.Request {
	r := httptest.NewRequest("GET", "http://example.test/admin/member/info", nil)
	r.Header.Set("Authorization", "Bearer "+header)
	return &ghttp.Request{Request: r}
}
