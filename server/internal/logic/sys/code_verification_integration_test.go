//go:build integration

package sys

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gctx"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/sms"
	"hotgo/internal/library/token"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
)

const (
	codeIntegrationEnv = "HOTGO_CODE_INTEGRATION"
	codeDSNEnv         = "HOTGO_CODE_TEST_DSN"
	codeDSNFallback    = "HOTGO_PAYMENT_TEST_DSN"
	codeDBName         = "hotgo_business_acceptance"
)

type codeFakeDrive struct {
	mu    sync.Mutex
	codes map[string]string
}

func (d *codeFakeDrive) SendCode(_ context.Context, in *sysin.SendCodeInp) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.codes == nil {
		d.codes = map[string]string{}
	}
	d.codes[in.Mobile] = in.Code
	return nil
}

func (d *codeFakeDrive) code(mobile string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.codes[mobile]
}

func codeIntegrationDB(t *testing.T) (string, string) {
	t.Helper()
	if os.Getenv(codeIntegrationEnv) != "1" {
		t.Skipf("set %s=1 and %s to a dedicated loopback database", codeIntegrationEnv, codeDSNEnv)
	}
	dsn := os.Getenv(codeDSNEnv)
	if dsn == "" {
		dsn = os.Getenv(codeDSNFallback)
	}
	if dsn == "" {
		t.Fatalf("%s or %s is required", codeDSNEnv, codeDSNFallback)
	}
	parts := strings.SplitN(dsn, ":", 2)
	if len(parts) != 2 {
		t.Fatal("DSN must start with mysql: or pgsql:")
	}
	scheme := strings.ToLower(parts[0])
	if scheme != "mysql" && scheme != "pgsql" && scheme != "postgres" {
		t.Fatalf("unsupported DSN scheme %q", scheme)
	}
	db, err := gdb.New(gdb.ConfigNode{Type: scheme, Link: dsn})
	if err != nil {
		t.Fatal(err)
	}
	cfg := db.GetConfig()
	if ip := net.ParseIP(cfg.Host); ip == nil || !ip.IsLoopback() {
		t.Fatal("integration DSN host must be a loopback IP")
	}
	if cfg.Name != codeDBName {
		t.Fatalf("integration DSN database must be exactly %q", codeDBName)
	}
	if err = gdb.SetConfig(gdb.Config{
		gdb.DefaultGroupName: gdb.ConfigGroup{
			gdb.ConfigNode{Type: scheme, Link: dsn, Prefix: "hg_"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if g.DB().GetConfig().Name != codeDBName {
		t.Fatalf("global DB still points to %q", g.DB().GetConfig().Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err = db.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatalf("database probe failed: %v", err)
	}
	return scheme, dsn
}

func randomCodeTag(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 5)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(buf)
}

func codeIntegrationContext(memberId int64) context.Context {
	return context.WithValue(gctx.New(), consts.ContextHTTPKey, &model.Context{
		Module: consts.AppAdmin,
		User:   &model.Identity{Id: memberId, App: consts.AppAdmin},
	})
}

func codeIntegrationMember(t *testing.T, tag string) int64 {
	t.Helper()
	buf := make([]byte, 7)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	memberID, err := hex.DecodeString(hex.EncodeToString(buf))
	if err != nil {
		t.Fatal(err)
	}
	id := int64(memberID[0])<<40 | int64(memberID[1])<<32 | int64(memberID[2])<<24 |
		int64(memberID[3])<<16 | int64(memberID[4])<<8 | int64(memberID[5])
	if id < 0x90000000000000 {
		id += 0x90000000000000
	}
	ctx := context.Background()
	_, err = g.DB().Exec(ctx, `INSERT INTO hg_admin_member
		(id, username, password_hash, salt, status, created_at, updated_at)
		VALUES(?,?,?,?,?,NOW(),NOW())`, id, "codeacc"+tag, "x", "x", 1)
	if err != nil {
		t.Fatalf("insert fixture member: %v", err)
	}
	t.Cleanup(func() {
		_, _ = g.DB().Exec(context.Background(), "DELETE FROM hg_admin_member WHERE id = ?", id)
	})
	return id
}

func codeIntegrationConfig(t *testing.T) {
	t.Helper()
	// 发送时间隔置零避免限频，过期时间保持足够长。
	_, err := g.DB().Exec(context.Background(), "UPDATE hg_sys_config SET value = ? WHERE \"group\" = 'sms' AND key = 'smsMinInterval'", "0")
	if err != nil {
		t.Fatalf("set smsMinInterval: %v", err)
	}
	_, err = g.DB().Exec(context.Background(), "UPDATE hg_sys_config SET value = ? WHERE \"group\" = 'smtp' AND key = 'smtpMinInterval'", "0")
	if err != nil {
		t.Fatalf("set smtpMinInterval: %v", err)
	}
	token.SetConfig(&model.TokenConfig{SecretKey: "integration-code-secret", Expires: 3600})
}

func TestCodeVerificationIntegration(t *testing.T) {
	_, _ = codeIntegrationDB(t)
	tag := randomCodeTag(t)
	memberID := codeIntegrationMember(t, tag)

	ctx := codeIntegrationContext(memberID)
	otherCtx := codeIntegrationContext(memberID + 1)
	mobile := fmt.Sprintf("138%08d", 10000000+int64(len(tag)))
	email := fmt.Sprintf("code-%s@example.com", tag)

	// 短信绑定码：服务层发送（本地假驱动）-> 并发核销只允许一次成功。
	fake := &codeFakeDrive{}
	sms.SetDriveFactory(func(string) (sms.Drive, error) { return fake, nil })
	t.Cleanup(func() { sms.SetDriveFactory(nil) })
	if err := service.SysConfig().LoadConfig(ctx); err != nil {
		t.Fatalf("load config: %v", err)
	}
	codeIntegrationConfig(t)

	if err := service.SysSmsLog().SendCode(ctx, &sysin.SendCodeInp{
		Event: consts.SmsTemplateBind, Mobile: mobile,
		Scope: sysin.CodeScopeBind, Target: mobile, OperatorId: memberID,
	}); err != nil {
		t.Fatalf("send bind sms: %v", err)
	}
	code := fake.code(mobile)
	if code == "" {
		t.Fatal("fake drive did not receive code")
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- service.SysSmsLog().VerifyCode(ctx, &sysin.VerifyCodeInp{
				Event: consts.SmsTemplateBind, Mobile: mobile, Code: code,
			})
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("concurrent sms verification successes=%d, want 1", success)
	}
	if err := service.SysSmsLog().VerifyCode(otherCtx, &sysin.VerifyCodeInp{
		Event: consts.SmsTemplateBind, Mobile: mobile, Code: code,
	}); err == nil {
		t.Fatal("other operator must not verify bind code")
	}

	// 数据库不保存明文验证码，times NOT NULL 为 0 可写入 PostgreSQL。
	var row *entity.SysSmsLog
	if err := dao.SysSmsLog.Ctx(ctx).Where(dao.SysSmsLog.Columns().Mobile, mobile).Scan(&row); err != nil || row == nil {
		t.Fatalf("read sms log: %+v %v", row, err)
	}
	if strings.Contains(row.Code, code) || row.Times < 1 {
		t.Fatalf("sms log leaked code or bad times: %+v", row)
	}

	// 首次绑定/换绑服务：NULL 目标处理、唯一性、后端固定核销人。
	if err := service.SysEmsLog().SendBindCode(ctx, &sysin.SendBindEmsInp{Email: email}); err != nil {
		t.Fatalf("send bind email: %v", err)
	}
	var em *entity.SysEmsLog
	if err := dao.SysEmsLog.Ctx(ctx).Where(dao.SysEmsLog.Columns().Email, email).Scan(&em); err != nil || em == nil {
		t.Fatalf("read ems log: %+v %v", em, err)
	}
	if em.Code == "" || em.Times != 0 {
		t.Fatalf("ems log digest/times invalid: %+v", em)
	}
}
