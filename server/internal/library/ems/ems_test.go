package ems

import (
	"strings"
	"testing"

	"hotgo/internal/model"
)

func TestSendValidatesRecipientsAndBuildsMessage(t *testing.T) {
	old := sendMail
	t.Cleanup(func() { sendMail = old })
	var gotRecipients []string
	var gotMsg string
	sendMail = func(_ *model.EmailConfig, recipients []string, msg []byte) error {
		gotRecipients = append([]string{}, recipients...)
		gotMsg = string(msg)
		return nil
	}

	cfg := &model.EmailConfig{Host: "smtp.example.com", Port: 587, User: "noreply@example.com", SendName: "HotGo"}
	if err := Send(cfg, "a@example.com;b@example.com", "验证码", "<p>123456</p>"); err != nil {
		t.Fatalf("valid send: %v", err)
	}
	if len(gotRecipients) != 2 || gotRecipients[0] != "a@example.com" || gotRecipients[1] != "b@example.com" {
		t.Fatalf("recipients: %v", gotRecipients)
	}
	if !strings.Contains(gotMsg, "Subject: 验证码") || !strings.Contains(gotMsg, "text/html") || !strings.Contains(gotMsg, "123456") {
		t.Fatalf("message mismatch: %s", gotMsg)
	}

	if err := Send(cfg, "not-an-email", "x", "y"); err == nil {
		t.Fatal("invalid recipient must be rejected")
	}
	if err := Send(nil, "a@example.com", "x", "y"); err == nil {
		t.Fatal("nil config must be rejected")
	}
	if err := Send(cfg, "a@example.com", "bad\r\nBcc: x@example.com", "y"); err == nil {
		t.Fatal("header injection must be rejected")
	}
}

func TestSmtpHostPort(t *testing.T) {
	host, port, err := smtpHostPort(&model.EmailConfig{Host: "smtp.example.com", Port: 465})
	if err != nil || host != "smtp.example.com" || port != "465" {
		t.Fatalf("host=%q port=%q err=%v", host, port, err)
	}
	host, port, err = smtpHostPort(&model.EmailConfig{Addr: "smtp.example.com:587"})
	if err != nil || host != "smtp.example.com" || port != "587" {
		t.Fatalf("addr host=%q port=%q err=%v", host, port, err)
	}
	if _, _, err = smtpHostPort(&model.EmailConfig{}); err == nil {
		t.Fatal("empty host/port must fail")
	}
}
