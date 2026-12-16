package common

import (
	"context"
	"testing"

	"hotgo/api/admin/common"
	"hotgo/internal/consts"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
)

type scopeTestSmsService struct {
	service.ISysSmsLog
	last *sysin.SendCodeInp
}

func (s *scopeTestSmsService) SendCode(_ context.Context, in *sysin.SendCodeInp) error {
	copy := *in
	s.last = &copy
	return nil
}

func TestSendSmsPublicEventRestriction(t *testing.T) {
	// 该包测试不加载全局 logic init，直接注册本地替身并在结束后清空。
	fake := &scopeTestSmsService{}
	service.RegisterSysSmsLog(fake)
	t.Cleanup(func() { service.RegisterSysSmsLog(nil) })

	c := &cSms{}
	for _, event := range []string{consts.SmsTemplateLogin, consts.SmsTemplateRegister} {
		if _, err := c.SendSms(context.Background(), &common.SendSmsReq{
			SendCodeInp: sysin.SendCodeInp{Event: event, Mobile: "13800138000", Scope: sysin.CodeScopeTest},
		}); err != nil {
			t.Fatalf("public event %s: %v", event, err)
		}
		if fake.last == nil || fake.last.Scope != sysin.CodeScopeBusiness {
			t.Fatalf("public scope not forced: %+v", fake.last)
		}
	}
	for _, event := range []string{consts.SmsTemplateCode, consts.SmsTemplateBind, consts.SmsTemplateResetPwd} {
		if _, err := c.SendSms(context.Background(), &common.SendSmsReq{
			SendCodeInp: sysin.SendCodeInp{Event: event, Mobile: "13800138000"},
		}); err == nil {
			t.Fatalf("non-public event %s must be rejected", event)
		}
	}
}
