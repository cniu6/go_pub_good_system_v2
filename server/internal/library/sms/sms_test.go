package sms

import (
	"context"
	"errors"
	"testing"

	dysmsapi20170525 "github.com/alibabacloud-go/dysmsapi-20170525/v3/client"
	util "github.com/alibabacloud-go/tea-utils/v2/service"
	"github.com/alibabacloud-go/tea/tea"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	sms "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/sms/v20210111"
	"hotgo/internal/consts"
	"hotgo/internal/model"
	"hotgo/internal/model/input/sysin"
)

type fakeAliyunSender struct {
	response *dysmsapi20170525.SendSmsResponse
	err      error
	request  *dysmsapi20170525.SendSmsRequest
}

func (f *fakeAliyunSender) SendSmsWithOptions(request *dysmsapi20170525.SendSmsRequest, _ *util.RuntimeOptions) (*dysmsapi20170525.SendSmsResponse, error) {
	f.request = request
	return f.response, f.err
}

type fakeTencentSender struct {
	response *sms.SendSmsResponse
	err      error
	request  *sms.SendSmsRequest
}

func (f *fakeTencentSender) SendSmsWithContext(_ context.Context, request *sms.SendSmsRequest) (*sms.SendSmsResponse, error) {
	f.request = request
	return f.response, f.err
}

func setSmsTestConfig(t *testing.T, cfg *model.SmsConfig) {
	t.Helper()
	old := GetConfig()
	t.Cleanup(func() { SetConfig(old) })
	SetConfig(cfg)
}

func TestNewRejectsUnknownDrive(t *testing.T) {
	if _, err := New("not-exists"); err == nil {
		t.Fatal("unknown sms drive must return error")
	}
	if _, err := New(consts.SmsDriveAliYun); err != nil {
		t.Fatalf("aliyun drive: %v", err)
	}
	if _, err := New(consts.SmsDriveTencent); err != nil {
		t.Fatalf("tencent drive: %v", err)
	}
}

func TestAliyunSendCodeChecksBusinessCode(t *testing.T) {
	setSmsTestConfig(t, &model.SmsConfig{
		AliYunAccessKeyID: "test-ak", AliYunAccessKeySecret: "test-sk", AliYunSign: "sign",
	})
	in := &sysin.SendCodeInp{Mobile: "13800138000", Template: "SMS_1", Code: "123456"}

	okSender := &fakeAliyunSender{response: &dysmsapi20170525.SendSmsResponse{
		StatusCode: tea.Int32(200),
		Body:       &dysmsapi20170525.SendSmsResponseBody{Code: tea.String("OK"), Message: tea.String("OK")},
	}}
	if err := (&AliYunDrive{sender: okSender}).SendCode(context.Background(), in); err != nil {
		t.Fatalf("accepted response: %v", err)
	}
	if okSender.request == nil || tea.StringValue(okSender.request.TemplateParam) != `{"code":"123456"}` {
		t.Fatalf("unexpected request: %+v", okSender.request)
	}

	failedSender := &fakeAliyunSender{response: &dysmsapi20170525.SendSmsResponse{
		Body: &dysmsapi20170525.SendSmsResponseBody{Code: tea.String("isv.BUSINESS_LIMIT_CONTROL"), Message: tea.String("limit")},
	}}
	if err := (&AliYunDrive{sender: failedSender}).SendCode(context.Background(), in); err == nil {
		t.Fatal("non-OK aliyun response must be treated as failure")
	}

	netSender := &fakeAliyunSender{err: errors.New("timeout")}
	if err := (&AliYunDrive{sender: netSender}).SendCode(context.Background(), in); err == nil {
		t.Fatal("aliyun transport error must be returned")
	}
}

func TestTencentSendCodeChecksStatusAndPhone(t *testing.T) {
	setSmsTestConfig(t, &model.SmsConfig{
		TencentSecretId: "id", TencentSecretKey: "key", TencentAppId: "1400000000", TencentSign: "sign",
		TencentEndpoint: "sms.tencentcloudapi.com", TencentRegion: "ap-guangzhou",
	})
	in := &sysin.SendCodeInp{Mobile: "13800138000", Template: "12345", Code: "654321"}

	okSender := &fakeTencentSender{response: &sms.SendSmsResponse{Response: &sms.SendSmsResponseParams{
		RequestId: common.StringPtr("req-1"),
		SendStatusSet: []*sms.SendStatus{{
			Code: common.StringPtr("Ok"), PhoneNumber: common.StringPtr("+8613800138000"), SerialNo: common.StringPtr("serial"),
		}},
	}}}
	if err := (&TencentDrive{sender: okSender}).SendCode(context.Background(), in); err != nil {
		t.Fatalf("accepted response: %v", err)
	}
	if okSender.request == nil || len(okSender.request.PhoneNumberSet) != 1 || *okSender.request.PhoneNumberSet[0] != "+8613800138000" {
		t.Fatalf("unexpected phone request: %+v", okSender.request)
	}

	failedSender := &fakeTencentSender{response: &sms.SendSmsResponse{Response: &sms.SendSmsResponseParams{
		SendStatusSet: []*sms.SendStatus{{Code: common.StringPtr("FailedOperation.TemplateIncorrectOrUnapproved")}},
	}}}
	if err := (&TencentDrive{sender: failedSender}).SendCode(context.Background(), in); err == nil {
		t.Fatal("non-Ok tencent status must be treated as failure")
	}

	emptySender := &fakeTencentSender{response: &sms.SendSmsResponse{Response: &sms.SendSmsResponseParams{}}}
	if err := (&TencentDrive{sender: emptySender}).SendCode(context.Background(), in); err == nil {
		t.Fatal("empty tencent status must be treated as failure")
	}

	if err := (&TencentDrive{sender: &fakeTencentSender{err: errors.New("network")}}).SendCode(context.Background(), in); err == nil {
		t.Fatal("tencent transport error must be returned")
	}

	if got := formatTencentPhone("+8613800138000"); got != "+8613800138000" {
		t.Fatalf("e164 phone duplicated prefix: %s", got)
	}
}

func TestSmsConfigConcurrentAccess(t *testing.T) {
	setSmsTestConfig(t, &model.SmsConfig{SmsDrive: consts.SmsDriveAliYun, AliYunSign: "old"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			SetConfig(&model.SmsConfig{SmsDrive: consts.SmsDriveAliYun, AliYunSign: "new"})
		}
	}()
	for i := 0; i < 100; i++ {
		c := GetConfig()
		if c == nil || c.SmsDrive != consts.SmsDriveAliYun {
			t.Fatalf("unexpected config snapshot: %+v", c)
		}
	}
	<-done
}

func TestConfigSnapshotIsIndependent(t *testing.T) {
	setSmsTestConfig(t, &model.SmsConfig{SmsDrive: consts.SmsDriveAliYun, AliYunSign: "original"})
	cfg := GetConfig()
	cfg.AliYunSign = "mutated"
	if got := GetConfig().AliYunSign; got != "original" {
		t.Fatalf("snapshot mutation leaked into config: %s", got)
	}
}
