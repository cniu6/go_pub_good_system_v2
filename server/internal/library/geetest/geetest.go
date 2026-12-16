// Package geetest
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package geetest

// 极验 GT4 服务端二次校验
// 前端滑块通过后返回 lot_number/captcha_output/pass_token/gen_time/captcha_id，
// 服务端用 captchaKey 对 lot_number 做 HMAC-SHA256 签名后请求极验校验接口确认结果。

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

const (
	validateURL = "https://gcaptcha4.geetest.com/validate"
	// 极验成功响应很小，限制响应体避免异常上游占用内存。
	maxResponseBytes = 64 << 10
)

var (
	verifyURL    = validateURL
	verifyClient = &http.Client{Timeout: 5 * time.Second}
)

// Params 前端极验组件回调的验证参数
type Params struct {
	LotNumber     string `json:"lot_number"`
	CaptchaOutput string `json:"captcha_output"`
	PassToken     string `json:"pass_token"`
	GenTime       string `json:"gen_time"`
	CaptchaId     string `json:"captcha_id"`
}

// Verify 校验前端回传的极验结果。captchaId 为公开的验证ID，captchaKey 为服务端密钥（不下发前端）
func Verify(ctx context.Context, captchaId, captchaKey string, p *Params) error {
	if captchaId == "" || captchaKey == "" {
		return gerror.New("极验未配置，请联系管理员")
	}
	if p == nil || p.LotNumber == "" || p.PassToken == "" || p.CaptchaOutput == "" || p.GenTime == "" {
		return gerror.New("请先完成滑块验证")
	}
	if p.CaptchaId != "" && p.CaptchaId != captchaId {
		return gerror.New("极验验证参数不匹配")
	}

	h := hmac.New(sha256.New, []byte(captchaKey))
	h.Write([]byte(p.LotNumber))
	signToken := hex.EncodeToString(h.Sum(nil))

	form := url.Values{
		"lot_number":     {p.LotNumber},
		"captcha_output": {p.CaptchaOutput},
		"pass_token":     {p.PassToken},
		"gen_time":       {p.GenTime},
		"captcha_id":     {captchaId},
		"sign_token":     {signToken},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, verifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return gerror.Wrap(err, "创建极验服务请求失败")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := verifyClient.Do(req)
	if err != nil {
		return gerror.Wrap(err, "极验服务请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return gerror.Newf("极验服务返回异常状态码：%d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return gerror.Wrap(err, "读取极验服务响应失败")
	}
	if len(body) > maxResponseBytes {
		return gerror.New("极验服务响应过大")
	}

	var result struct {
		Result string `json:"result"`
		Reason string `json:"reason"`
	}
	if err = json.Unmarshal(body, &result); err != nil {
		return gerror.Wrap(err, "极验服务响应解析失败")
	}
	if result.Result != "success" {
		if result.Reason != "" {
			return gerror.New("验证失败：" + result.Reason)
		}
		return gerror.New("验证失败，请重试")
	}
	return nil
}
