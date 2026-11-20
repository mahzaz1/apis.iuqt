package mail

import (
	"fmt"
	"net"
	"net/smtp"
	"strings"
)

// Config holds SMTP settings loaded from environment variables.
type Config struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
}

// Sender sends transactional email messages.
type Sender interface {
	Send(to, subject, body string) error
	Configured() bool
}

// SMTPSender sends email through an SMTP server.
type SMTPSender struct {
	cfg Config
}

// NewSMTPSender creates an SMTP email sender.
func NewSMTPSender(cfg Config) *SMTPSender {
	return &SMTPSender{cfg: cfg}
}

// Configured reports whether SMTP credentials are present.
func (s *SMTPSender) Configured() bool {
	if s == nil {
		return false
	}
	return s.cfg.Host != "" && s.cfg.Port != "" && s.cfg.Username != "" && s.cfg.Password != "" && s.cfg.From != ""
}

// MissingEnv lists required environment variable names that are unset.
func (s *SMTPSender) MissingEnv() []string {
	missing := make([]string, 0, 5)
	if s.cfg.Host == "" {
		missing = append(missing, "SMTP_HOST")
	}
	if s.cfg.Port == "" {
		missing = append(missing, "SMTP_PORT")
	}
	if s.cfg.Username == "" {
		missing = append(missing, "SMTP_USER (or GMAIL_USER)")
	}
	if s.cfg.Password == "" {
		missing = append(missing, "SMTP_PASSWORD (or GMAIL_APP_PASSWORD)")
	}
	if s.cfg.From == "" {
		missing = append(missing, "EMAIL_FROM")
	}
	return missing
}

// Send delivers a plain-text email message.
func (s *SMTPSender) Send(to, subject, body string) error {
	if !s.Configured() {
		return fmt.Errorf("smtp is not configured; missing: %s", strings.Join(s.MissingEnv(), ", "))
	}

	addr := net.JoinHostPort(s.cfg.Host, s.cfg.Port)
	auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)

	msg := strings.Builder{}
	msg.WriteString("From: " + s.cfg.From + "\r\n")
	msg.WriteString("To: " + to + "\r\n")
	msg.WriteString("Subject: " + subject + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(body)

	if err := smtp.SendMail(addr, auth, s.cfg.From, []string{to}, []byte(msg.String())); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return nil
}
