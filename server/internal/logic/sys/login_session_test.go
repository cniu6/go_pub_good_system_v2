package sys

import (
	"context"
	"strings"
	"testing"

	"github.com/gogf/gf/v2/database/gdb"
	"hotgo/internal/consts"
	_ "hotgo/internal/logic/admin" // 触发 AdminMember/AdminRole 服务注册
	"hotgo/internal/model"
	"hotgo/internal/model/input/adminin"
	"hotgo/internal/service"
)

// 说明：跨账号数据范围的“放行”路径依赖真实 AdminMember.FilterAuthModel(ctx, id).Count()，
// 需要数据库连接；这里只固化不依赖数据库的权限拒绝与上下文缺失隔离行为，
// 超管放行通过 resolveTarget 的独立分支覆盖，避免测试误连线上库。

type sessionTestMember struct {
	service.IAdminMember
	superIds         map[int64]bool
	filterAuthCalled bool
}

func (m *sessionTestMember) VerifySuperId(_ context.Context, id int64) bool {
	return m.superIds[id]
}

func (m *sessionTestMember) FilterAuthModel(_ context.Context, _ int64) *gdb.Model {
	m.filterAuthCalled = true
	return nil
}

type sessionTestRole struct {
	service.IAdminRole
	allow bool
}

func (r *sessionTestRole) Verify(_ context.Context, _, _ string) bool {
	return r.allow
}

type sessionTestConfig struct {
	service.ISysConfig
	called bool
	multi  bool
}

func (c *sessionTestConfig) UpdateLoginMode(_ context.Context, multiLogin bool) error {
	c.called = true
	c.multi = multiLogin
	return nil
}

func sessionTestCtx(userId int64) context.Context {
	if userId <= 0 {
		return context.Background()
	}
	return context.WithValue(context.Background(), consts.ContextHTTPKey, &model.Context{
		User: &model.Identity{Id: userId, RoleId: 1, RoleKey: "test"},
	})
}

func installSessionTestServices(t *testing.T, member *sessionTestMember, role *sessionTestRole, conf *sessionTestConfig) {
	t.Helper()
	oldMember, oldRole, oldConfig := service.AdminMember(), service.AdminRole(), service.SysConfig()
	service.RegisterAdminMember(member)
	service.RegisterAdminRole(role)
	if conf != nil {
		service.RegisterSysConfig(conf)
	}
	t.Cleanup(func() {
		service.RegisterAdminMember(oldMember)
		service.RegisterAdminRole(oldRole)
		if conf != nil {
			service.RegisterSysConfig(oldConfig)
		}
	})
}

func TestSessionResolveTargetRequiresIdentity(t *testing.T) {
	member := &sessionTestMember{superIds: map[int64]bool{1: true}}
	role := &sessionTestRole{allow: true}
	installSessionTestServices(t, member, role, nil)
	s := NewSysLoginSession()

	for _, requested := range []int64{0, 8} {
		_, err := s.resolveTarget(sessionTestCtx(0), requested)
		if err == nil || !strings.Contains(err.Error(), "登录身份缺失") {
			t.Fatalf("resolveTarget(requested=%d) without identity err = %v, want identity error", requested, err)
		}
	}
	if member.filterAuthCalled {
		t.Fatal("cross-account authorization must not run without a login identity")
	}

	// 公开入口同样拒绝，不能通过传入 memberId 绕过身份校验。
	err := s.Kick(sessionTestCtx(0), &adminin.KickSessionInp{SessionId: "s1", MemberId: 8})
	if err == nil || !strings.Contains(err.Error(), "登录身份缺失") {
		t.Fatalf("Kick without identity err = %v, want identity error", err)
	}
	err = s.Kick(sessionTestCtx(0), &adminin.KickSessionInp{SessionId: "s1"})
	if err == nil || !strings.Contains(err.Error(), "登录身份缺失") {
		t.Fatalf("Kick self without identity err = %v, want identity error", err)
	}
}

func TestSessionResolveTargetSelfAllowed(t *testing.T) {
	member := &sessionTestMember{superIds: map[int64]bool{}}
	role := &sessionTestRole{allow: false}
	installSessionTestServices(t, member, role, nil)

	target, err := NewSysLoginSession().resolveTarget(sessionTestCtx(7), 0)
	if err != nil || target != 7 {
		t.Fatalf("resolveTarget(self) = %d, %v, want 7, nil", target, err)
	}
	if member.filterAuthCalled {
		t.Fatal("self access must not trigger cross-account data scope query")
	}
}

func TestSessionResolveTargetCrossAccountDeniedWithoutPermission(t *testing.T) {
	member := &sessionTestMember{superIds: map[int64]bool{7: false}}
	role := &sessionTestRole{allow: false}
	installSessionTestServices(t, member, role, nil)

	_, err := NewSysLoginSession().resolveTarget(sessionTestCtx(7), 8)
	if err == nil || !strings.Contains(err.Error(), "没有权限") {
		t.Fatalf("cross-account without /member/edit err = %v, want permission error", err)
	}
	if member.filterAuthCalled {
		t.Fatal("permission denial must short-circuit before data scope query")
	}
}

func TestSessionResolveTargetCrossAccountDeniedOutsideDataScope(t *testing.T) {
	member := &sessionTestMember{superIds: map[int64]bool{7: false}}
	role := &sessionTestRole{allow: true}
	installSessionTestServices(t, member, role, nil)

	_, err := NewSysLoginSession().resolveTarget(sessionTestCtx(7), 8)
	if err == nil || !strings.Contains(err.Error(), "没有权限") {
		t.Fatalf("cross-account outside data scope err = %v, want permission error", err)
	}
	if !member.filterAuthCalled {
		t.Fatal("data scope must be checked even when route permission is granted")
	}
}

func TestSessionResolveTargetSuperAdminAllowed(t *testing.T) {
	member := &sessionTestMember{superIds: map[int64]bool{7: true}}
	role := &sessionTestRole{allow: false}
	installSessionTestServices(t, member, role, nil)

	target, err := NewSysLoginSession().resolveTarget(sessionTestCtx(7), 8)
	if err != nil || target != 8 {
		t.Fatalf("resolveTarget(super) = %d, %v, want 8, nil", target, err)
	}
	if member.filterAuthCalled {
		t.Fatal("super admin should not need data scope filtering")
	}
}

func TestUpdateLoginModePermissionIsolation(t *testing.T) {
	conf := &sessionTestConfig{}
	member := &sessionTestMember{superIds: map[int64]bool{7: false}}
	installSessionTestServices(t, member, &sessionTestRole{allow: true}, conf)
	s := NewSysLoginSession()

	err := s.UpdateLoginMode(sessionTestCtx(7), &adminin.UpdateLoginModeInp{MultiLogin: true})
	if err == nil || !strings.Contains(err.Error(), "只有超级管理员") {
		t.Fatalf("non-super UpdateLoginMode err = %v, want super admin error", err)
	}
	if conf.called {
		t.Fatal("non-super must not reach SysConfig.UpdateLoginMode")
	}

	member.superIds[7] = true
	err = s.UpdateLoginMode(sessionTestCtx(7), &adminin.UpdateLoginModeInp{MultiLogin: true})
	if err != nil || !conf.called || !conf.multi {
		t.Fatalf("super UpdateLoginMode err = %v, called = %v, multi = %v", err, conf.called, conf.multi)
	}

	err = s.UpdateLoginMode(sessionTestCtx(0), &adminin.UpdateLoginModeInp{MultiLogin: true})
	if err == nil || !strings.Contains(err.Error(), "登录身份缺失") {
		t.Fatalf("UpdateLoginMode without identity err = %v, want identity error", err)
	}
}
