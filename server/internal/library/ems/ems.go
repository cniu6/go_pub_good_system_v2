// Package ems
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package ems

import (
	"crypto/tls"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"hotgo/internal/model"
	"hotgo/utility/validate"
)

// sendMail 是 SMTP 发送边界，测试可替换为本地假发送器；生产默认走真实 SMTP。
var sendMail = sendMailSMTP

// Send 发送邮件入口
func Send(config *model.EmailConfig, to string, subject string, body string) error {
	return sendToMail(config, to, subject, body, "html")
}

func sendToMail(config *model.EmailConfig, to, subject, body, mailType string) error {
	if config == nil {
		return gerror.New("邮件配置不能为空")
	}

	contentType := "Content-Type: text/plain; charset=UTF-8"
	sendTo := strings.Split(to, ";")
	if len(sendTo) == 0 {
		return gerror.New("收件人不能为空")
	}
	for i := range sendTo {
		sendTo[i] = strings.TrimSpace(sendTo[i])
		if !validate.IsEmail(sendTo[i]) {
			return gerror.Newf("邮件格式不正确，请检查：%v", sendTo[i])
		}
	}
	if mailType == "html" {
		contentType = "Content-Type: text/html; charset=UTF-8"
	}
	if strings.ContainsAny(subject, "\r\n") ||
		strings.ContainsAny(config.User, "\r\n<>") ||
		strings.ContainsAny(config.SendName, "\r\n<>") ||
		strings.ContainsAny(strings.Join(sendTo, ";"), "\r\n") {
		return gerror.New("邮件头包含非法字符")
	}

	msg := []byte("To: " + strings.Join(sendTo, "; ") +
		"\r\nFrom: " + config.SendName + "<" + config.User + ">" +
		"\r\nSubject: " + subject +
		"\r\n" + contentType + "\r\n\r\n" + body)
	return sendMail(config, sendTo, msg)
}

// sendMailSMTP 按端口选择传输方式：465 使用隐式 TLS，其他端口在服务端支持时升级 STARTTLS。
func sendMailSMTP(config *model.EmailConfig, recipients []string, msg []byte) error {
	if config == nil {
		return gerror.New("邮件配置不能为空")
	}
	host, port, err := smtpHostPort(config)
	if err != nil {
		return err
	}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 10 * time.Second}

	var (
		c    *smtp.Client
		conn net.Conn
	)
	if port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(host, port), tlsConfig)
		if err != nil {
			return gerror.Wrap(err, "连接 SMTP TLS 服务失败")
		}
		c, err = smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return gerror.Wrap(err, "创建 SMTP 客户端失败")
		}
	} else {
		conn, err = dialer.Dial("tcp", net.JoinHostPort(host, port))
		if err != nil {
			return gerror.Wrap(err, "连接 SMTP 服务失败")
		}
		c, err = smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return gerror.Wrap(err, "创建 SMTP 客户端失败")
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err = c.StartTLS(tlsConfig); err != nil {
				_ = c.Close()
				return gerror.Wrap(err, "SMTP STARTTLS 握手失败")
			}
		}
	}
	defer c.Close()
	// 覆盖 AUTH/STARTTLS/DATA 等后续阶段，避免握手或写入无限等待。
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	if config.User != "" || config.Password != "" {
		auth := smtp.PlainAuth("", config.User, config.Password, host)
		if err = c.Auth(auth); err != nil {
			return gerror.Wrap(err, "SMTP 认证失败")
		}
	}
	if err = c.Mail(config.User); err != nil {
		return gerror.Wrap(err, "SMTP 发件人校验失败")
	}
	for _, recipient := range recipients {
		if err = c.Rcpt(recipient); err != nil {
			return gerror.Wrap(err, "SMTP 收件人校验失败")
		}
	}
	w, err := c.Data()
	if err != nil {
		return gerror.Wrap(err, "SMTP 开始写入邮件失败")
	}
	if _, err = w.Write(msg); err != nil {
		_ = w.Close()
		return gerror.Wrap(err, "SMTP 写入邮件内容失败")
	}
	if err = w.Close(); err != nil {
		return gerror.Wrap(err, "SMTP 提交邮件失败")
	}
	if err = c.Quit(); err != nil {
		return gerror.Wrap(err, "SMTP 结束会话失败")
	}
	return nil
}

func smtpHostPort(config *model.EmailConfig) (host, port string, err error) {
	host = strings.TrimSpace(config.Host)
	if config.Port > 0 {
		port = strconv.FormatInt(config.Port, 10)
	}
	if addr := strings.TrimSpace(config.Addr); addr != "" {
		if h, p, splitErr := net.SplitHostPort(addr); splitErr == nil {
			if host == "" {
				host = h
			}
			if port == "" {
				port = p
			}
		} else if host == "" {
			host = addr
		}
	}
	if host == "" {
		return "", "", gerror.New("SMTP 服务器不能为空")
	}
	if port == "" {
		return "", "", gerror.New("SMTP 端口不能为空")
	}
	if strings.ContainsAny(host, "\r\n") {
		return "", "", gerror.New("SMTP 服务器格式不正确")
	}
	return host, port, nil
}
