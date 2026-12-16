// Package sms
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sms

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	dysmsapi20170525 "github.com/alibabacloud-go/dysmsapi-20170525/v3/client"
	util "github.com/alibabacloud-go/tea-utils/v2/service"
	"github.com/alibabacloud-go/tea/tea"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/internal/model/input/sysin"
)

type aliyunSender interface {
	SendSmsWithOptions(request *dysmsapi20170525.SendSmsRequest, runtime *util.RuntimeOptions) (*dysmsapi20170525.SendSmsResponse, error)
}

type AliYunDrive struct {
	// sender 仅用于本地测试注入；为空时按配置创建 SDK 客户端。
	sender aliyunSender
}

// SendCode 发送验证码
func (d *AliYunDrive) SendCode(ctx context.Context, in *sysin.SendCodeInp) (err error) {
	cfg := GetConfig()
	if cfg == nil {
		return gerror.New("短信配置未初始化")
	}
	if strings.TrimSpace(cfg.AliYunAccessKeyID) == "" || strings.TrimSpace(cfg.AliYunAccessKeySecret) == "" {
		return gerror.New("阿里云短信 AccessKey 未配置")
	}
	if in == nil {
		return gerror.New("短信发送参数不能为空")
	}

	templateParam, err := json.Marshal(map[string]string{"code": in.Code})
	if err != nil {
		return gerror.Wrap(err, "编码短信模板参数失败")
	}
	sendSmsRequest := &dysmsapi20170525.SendSmsRequest{
		PhoneNumbers:  tea.String(in.Mobile),
		SignName:      tea.String(cfg.AliYunSign),
		TemplateCode:  tea.String(in.Template),
		TemplateParam: tea.String(string(templateParam)),
	}

	sender := d.sender
	if sender == nil {
		var client *dysmsapi20170525.Client
		client, err = d.CreateClient(tea.String(cfg.AliYunAccessKeyID), tea.String(cfg.AliYunAccessKeySecret))
		if err != nil {
			return gerror.Wrap(err, "创建阿里云短信客户端失败")
		}
		sender = client
	}
	if err = ctx.Err(); err != nil {
		return gerror.Wrap(err, "阿里云短信发送已取消")
	}

	var response *dysmsapi20170525.SendSmsResponse
	err = func() (_e error) {
		defer func() {
			if r := recover(); r != nil {
				_e = gerror.Newf("阿里云短信 SDK 异常: %v", r)
			}
		}()
		// 传输超时与配置快照一致：同一份 cfg 决定驱动、密钥和超时。
		runtime := (&util.RuntimeOptions{}).SetConnectTimeout(5).SetReadTimeout(10)
		response, err = sender.SendSmsWithOptions(sendSmsRequest, runtime)
		return err
	}()
	if err != nil {
		return gerror.Wrap(err, "阿里云短信发送请求失败")
	}
	if err = validateAliyunSendResponse(response); err != nil {
		return err
	}
	g.Log().Debugf(ctx, "aliyun.sendCode accepted requestId:%v bizId:%v", tea.StringValue(response.Body.RequestId), tea.StringValue(response.Body.BizId))
	return nil
}

// validateAliyunSendResponse 校验阿里云 SendSms 的受理结果；Code=OK 仅表示请求被受理，不代表送达。
func validateAliyunSendResponse(response *dysmsapi20170525.SendSmsResponse) error {
	if response == nil || response.Body == nil {
		return gerror.New("阿里云短信响应为空")
	}
	body := response.Body
	code := tea.StringValue(body.Code)
	if code != "OK" {
		message := tea.StringValue(body.Message)
		if message != "" {
			return gerror.Newf("阿里云短信发送失败(code:%s message:%s requestId:%s)", code, message, tea.StringValue(body.RequestId))
		}
		return gerror.Newf("阿里云短信发送失败(code:%s requestId:%s)", code, tea.StringValue(body.RequestId))
	}
	return nil
}

// CreateClient 使用AK&SK初始化账号Client
func (d *AliYunDrive) CreateClient(accessKeyId *string, accessKeySecret *string) (result *dysmsapi20170525.Client, err error) {
	if accessKeyId == nil || tea.StringValue(accessKeyId) == "" || accessKeySecret == nil || tea.StringValue(accessKeySecret) == "" {
		return nil, errors.New("阿里云短信 AccessKey 不完整")
	}
	conf := &openapi.Config{
		// 必填，您的 AccessKey ID
		AccessKeyId: accessKeyId,
		// 必填，您的 AccessKey Secret
		AccessKeySecret: accessKeySecret,
	}
	// 访问的域名
	conf.Endpoint = tea.String("dysmsapi.aliyuncs.com")
	return dysmsapi20170525.NewClient(conf)
}
