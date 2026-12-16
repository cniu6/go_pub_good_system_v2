// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"hotgo/internal/library/token"
)

// 验证码用途只能在服务端确定，客户端不能通过请求字段切换。
const codeScopeBusiness = "business"
const codeScopeBind = "bind"
const codeScopeTest = "test"

// codeDigestPrefix 标记新格式；旧短期验证码无法被新校验逻辑通过，必须重发。
const codeDigestPrefix = "v2:"

// codeSecret 取服务端令牌签名密钥作为摘要密钥；缺少密钥时拒绝签/验验证码。
func codeSecret(ctx context.Context) ([]byte, error) {
	cfg := token.GetConfig()
	if cfg == nil || cfg.SecretKey == "" {
		return nil, gerror.New("服务端验证码密钥未配置")
	}
	return []byte(cfg.SecretKey), nil
}

// hashCode 生成带服务端密钥、随机盐和绑定目标的摘要。真实验证码不入库；
// 摘要以 "v2:盐:摘要" 形式保存在原 code 字段，旧短期验证码不会通过新校验。
func hashCode(ctx context.Context, code, salt, scope, target string, operatorId int64) (string, error) {
	secret, err := codeSecret(ctx)
	if err != nil {
		return "", err
	}
	if scope == codeScopeBind && operatorId <= 0 {
		return "", gerror.New("绑定操作人不能为空")
	}
	h := hmac.New(sha256.New, secret)
	_, _ = h.Write([]byte(fmt.Sprintf("%s|%s|%s|%s|%d|%s",
		codeDigestPrefix, code, salt, scope, operatorId, target)))
	return codeDigestPrefix + salt + ":" + base64.RawURLEncoding.EncodeToString(h.Sum(nil)), nil
}

// newCodeSalt 生成一次性随机盐。
func newCodeSalt() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", gerror.Wrap(err, "生成验证码盐失败")
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// verifyCodeDigest 用常量时间比较摘要，避免泄漏匹配前缀。
func verifyCodeDigest(ctx context.Context, stored, code, scope, target string, operatorId int64) bool {
	parts := strings.Split(stored, ":")
	if len(parts) != 3 || parts[0] != "v2" || parts[1] == "" {
		return false
	}
	want, err := hashCode(ctx, code, parts[1], scope, target, operatorId)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(stored), []byte(want))
}

// redactCodeInContent 只用于落库日志：邮件正文中的验证码替换为掩码，发送仍使用原文。
func redactCodeInContent(content, code string) string {
	if code == "" {
		return content
	}
	return strings.ReplaceAll(content, code, "******")
}
