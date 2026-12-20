package sys

import (
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gtime"
	"hotgo/internal/model"
	"hotgo/internal/model/entity"
)

func TestLegacyCodeLogsStillEnforceEmailSendInterval(t *testing.T) {
	log := &entity.SysEmsLog{
		Code:      "123456", // 升级前格式的明文验证码，仅用于发送间隔，不可参与核销。
		CreatedAt: gtime.New(time.Now().Add(-10 * time.Second)),
	}
	err := NewSysEmsLog().AllowSend(nil, log, "login", &model.EmailConfig{MinInterval: 60})
	if err == nil || !strings.Contains(err.Error(), "发送频繁") {
		t.Fatalf("legacy email code should enforce min interval, got %v", err)
	}
}

func TestLegacyCodeLogsStillEnforceSmsSendInterval(t *testing.T) {
	log := &entity.SysSmsLog{
		Code:      "123456", // 升级前格式的明文验证码，仅用于发送间隔，不可参与核销。
		CreatedAt: gtime.New(time.Now().Add(-10 * time.Second)),
	}
	err := NewSysSmsLog().AllowSend(nil, log, "login", &model.SmsConfig{SmsMinInterval: 60})
	if err == nil || !strings.Contains(err.Error(), "发送频繁") {
		t.Fatalf("legacy SMS code should enforce min interval, got %v", err)
	}
}

func TestMissingLegacyCodeTimestampFailsClosed(t *testing.T) {
	if err := NewSysEmsLog().AllowSend(nil, &entity.SysEmsLog{Code: "123456"}, "login", &model.EmailConfig{MinInterval: 60}); err == nil {
		t.Fatal("email record with unknown timestamp should not bypass interval policy")
	}
	if err := NewSysSmsLog().AllowSend(nil, &entity.SysSmsLog{Code: "123456"}, "login", &model.SmsConfig{SmsMinInterval: 60}); err == nil {
		t.Fatal("SMS record with unknown timestamp should not bypass interval policy")
	}
}
