// Package sms
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sms

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/internal/model/input/sysin"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	sms "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/sms/v20210111"
)

type tencentSender interface {
	SendSmsWithContext(ctx context.Context, request *sms.SendSmsRequest) (*sms.SendSmsResponse, error)
}

type TencentDrive struct {
	// sender 仅用于本地测试注入；为空时按配置创建 SDK 客户端。
	sender tencentSender
}

// SendCode 发送验证码
func (d *TencentDrive) SendCode(ctx context.Context, in *sysin.SendCodeInp) error {
	cfg := GetConfig()
	if cfg == nil {
		return gerror.New("短信配置未初始化")
	}
	if strings.TrimSpace(cfg.TencentSecretId) == "" || strings.TrimSpace(cfg.TencentSecretKey) == "" {
		return gerror.New("腾讯云短信密钥未配置")
	}
	if in == nil {
		return gerror.New("短信发送参数不能为空")
	}

	sender := d.sender
	if sender == nil {
		credential := common.NewCredential(cfg.TencentSecretId, cfg.TencentSecretKey)
		cpf := profile.NewClientProfile()
		cpf.HttpProfile.ReqMethod = "POST"
		cpf.HttpProfile.ReqTimeout = 10
		if endpoint := strings.TrimSpace(cfg.TencentEndpoint); endpoint != "" {
			cpf.HttpProfile.Endpoint = endpoint
		}
		client, err := sms.NewClient(credential, cfg.TencentRegion, cpf)
		if err != nil {
			return gerror.Wrap(err, "创建腾讯云短信客户端失败")
		}
		sender = client
	}

	request := sms.NewSendSmsRequest()
	request.SmsSdkAppId = common.StringPtr(cfg.TencentAppId)
	request.SignName = common.StringPtr(cfg.TencentSign)
	request.TemplateId = common.StringPtr(in.Template)
	request.TemplateParamSet = common.StringPtrs([]string{in.Code})
	phone := formatTencentPhone(in.Mobile)
	request.PhoneNumberSet = common.StringPtrs([]string{phone})

	response, err := sender.SendSmsWithContext(ctx, request)
	if err != nil {
		return gerror.Wrap(err, "腾讯云短信发送请求失败")
	}
	if err = validateTencentSendResponse(response, phone); err != nil {
		return err
	}
	g.Log().Debugf(ctx, "tencent.sendCode accepted serialNo:%v requestId:%v",
		ptrString(response.Response.SendStatusSet[0].SerialNo), ptrString(response.Response.RequestId))
	return nil
}

// formatTencentPhone 将手机号转换为腾讯云要求的 E.164 格式，不重复拼接 +86。
func formatTencentPhone(mobile string) string {
	mobile = strings.TrimSpace(mobile)
	if strings.HasPrefix(mobile, "+") {
		return mobile
	}
	if strings.HasPrefix(mobile, "86") && len(mobile) == 13 {
		return "+" + mobile
	}
	return fmt.Sprintf("+86%s", mobile)
}

// validateTencentSendResponse 校验腾讯云 SendSms 的号码发送状态；Ok 仅表示请求被受理，不代表送达。
func validateTencentSendResponse(response *sms.SendSmsResponse, phone string) error {
	if response == nil || response.Response == nil {
		return gerror.New("腾讯云短信响应为空")
	}
	if len(response.Response.SendStatusSet) == 0 || response.Response.SendStatusSet[0] == nil {
		return gerror.Newf("腾讯云短信响应缺少发送状态(requestId:%s)", ptrString(response.Response.RequestId))
	}
	status := response.Response.SendStatusSet[0]
	code := ptrString(status.Code)
	if code == "Ok" && (ptrString(status.PhoneNumber) == "" || ptrString(status.PhoneNumber) == phone) {
		return nil
	}
	message := ptrString(status.Message)
	if message != "" {
		return gerror.Newf("腾讯云短信发送失败(code:%s message:%s requestId:%s)", code, message, ptrString(response.Response.RequestId))
	}
	return gerror.Newf("腾讯云短信发送失败(code:%s requestId:%s)", code, ptrString(response.Response.RequestId))
}

func ptrString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
