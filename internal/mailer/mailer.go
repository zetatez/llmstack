// Package mailer 提供 SMTP 验证码邮件发送（支持 STARTTLS 与 SMTPS）。
package mailer

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"llmstack/internal/config"
)

// Mailer 发送邮箱验证码。未配置 SMTP 时返回明确错误。
type Mailer interface {
	SendVerificationCode(to, code string, ttl time.Duration) error
}

// SMTP 是基于配置的 SMTP 发信实现。
type SMTP struct {
	cfg config.SMTPConfig
}

// New 根据配置构造发信器；host/from 为空时返回 disabledMailer。
func New(cfg config.SMTPConfig) Mailer {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.From) == "" {
		return disabledMailer{}
	}
	return &SMTP{cfg: cfg}
}

type disabledMailer struct{}

func (disabledMailer) SendVerificationCode(string, string, time.Duration) error {
	return errors.New("SMTP is not configured")
}

// NewWithConfig 保留给测试注入自定义 SMTP 传输的构造入口。
func NewSMTP(cfg config.SMTPConfig) *SMTP { return &SMTP{cfg: cfg} }

func (m *SMTP) address() string {
	return net.JoinHostPort(m.cfg.Host, fmt.Sprintf("%d", m.cfg.Port))
}

// SendVerificationCode 发送注册验证码邮件。
func (m *SMTP) SendVerificationCode(to, code string, ttl time.Duration) error {
	if m == nil {
		return errors.New("SMTP is not configured")
	}
	from := m.cfg.From
	subject := "LLMSTACK verification code"
	minutes := int(ttl.Minutes())
	if minutes <= 0 {
		minutes = 10
	}
	body := fmt.Sprintf("Your LLMSTACK verification code is: %s\r\n\r\n"+
		"It expires in %d minutes. If you did not request this, please ignore this email.\r\n",
		code, minutes)
	msg := strings.Join([]string{
		"From: " + from,
		"To: " + to,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"Date: " + time.Now().Format(time.RFC1123Z),
		"",
		body,
	}, "\r\n")

	implicitTLS := m.cfg.Port == 465
	var conn net.Conn
	var err error
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	if implicitTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", m.address(), &tls.Config{ServerName: m.cfg.Host})
	} else {
		conn, err = dialer.Dial("tcp", m.address())
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp client: %w", err)
	}
	defer c.Close()

	if !implicitTLS && m.cfg.TLSEnabled() {
		if err := c.StartTLS(&tls.Config{ServerName: m.cfg.Host}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if m.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := c.Mail(extractAddress(from)); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	return c.Quit()
}

func extractAddress(s string) string {
	if i := strings.LastIndex(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 0 {
			return strings.TrimSpace(s[i+1 : i+j])
		}
	}
	return strings.TrimSpace(s)
}
