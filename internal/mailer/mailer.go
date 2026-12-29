package mailer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Mailer sends transactional mail through an intranet SMTP relay.
// TLS modes: "none" (plain, default for intranet relays), "starttls", "tls" (implicit TLS, e.g. port 465).
type Mailer struct {
	Host string
	Port int
	User string
	Pass string
	From string
	TLS  string
}

func New(host string, port int, user, pass, from, tlsMode string) *Mailer {
	host = strings.TrimSpace(host)
	if port <= 0 {
		port = 25
	}
	from = strings.TrimSpace(from)
	if from == "" {
		if strings.Contains(user, "@") {
			from = user
		} else {
			from = "SuperWork <no-reply@superwork.local>"
		}
	}
	tlsMode = strings.ToLower(strings.TrimSpace(tlsMode))
	if tlsMode != "starttls" && tlsMode != "tls" {
		tlsMode = "none"
	}
	return &Mailer{Host: host, Port: port, User: user, Pass: pass, From: from, TLS: tlsMode}
}

func (m *Mailer) Enabled() bool { return m != nil && m.Host != "" }

// SendPasswordReset delivers a one-time verification code for self-service password reset.
func (m *Mailer) SendPasswordReset(ctx context.Context, to, name, code string, ttl time.Duration, publicURL string) error {
	if !m.Enabled() {
		return errors.New("smtp not configured")
	}
	display := name
	if display == "" {
		display = "用户"
	}
	mins := int(ttl.Minutes())
	if mins <= 0 {
		mins = 10
	}
	var sb strings.Builder
	sb.WriteString("您好，" + display + "：\n\n")
	sb.WriteString("您正在重置 SuperWork 账号（" + to + "）的登录密码，本次验证码为：\n\n")
	sb.WriteString("    " + code + "\n\n")
	sb.WriteString(fmt.Sprintf("验证码 %d 分钟内有效，仅可使用一次。请在重置密码页面输入该验证码并设置新密码。\n", mins))
	sb.WriteString("如果这不是您本人的操作，请忽略本邮件，您的密码不会被修改。\n\n")
	sb.WriteString("—— SuperWork 企业智能体平台")
	if publicURL != "" {
		sb.WriteString("\n" + publicURL)
	}
	return m.Send(ctx, to, "【SuperWork】重置密码验证码", sb.String())
}

// Send sends a UTF-8 plain text email via the configured SMTP relay.
func (m *Mailer) Send(ctx context.Context, to, subject, body string) error {
	if !m.Enabled() {
		return errors.New("smtp not configured")
	}
	addr := net.JoinHostPort(m.Host, strconv.Itoa(m.Port))
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}

	var conn net.Conn
	var err error
	if m.TLS == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial %s: %w", addr, err)
	}
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer c.Close()
	if m.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}
	if m.User != "" {
		// 内网中继常见「明文 + 账号密码」组合，使用允许非 TLS 的 PLAIN 认证
		if err := c.Auth(&plainAuth{username: m.User, password: m.Pass}); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	envelopeFrom := extractAddr(m.From)
	if err := c.Mail(envelopeFrom); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	msg := buildMessage(m.From, to, subject, body)
	if _, err := w.Write([]byte(msg)); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return c.Quit()
}

func buildMessage(from, to, subject, body string) string {
	var sb strings.Builder
	sb.WriteString("From: " + from + "\r\n")
	sb.WriteString("To: " + to + "\r\n")
	sb.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	sb.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	sb.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	sb.WriteString("X-Mailer: SuperWork\r\n\r\n")
	// normalize line endings to CRLF for SMTP
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")
	sb.WriteString(body)
	if !strings.HasSuffix(body, "\r\n") {
		sb.WriteString("\r\n")
	}
	return sb.String()
}

func extractAddr(from string) string {
	if a, err := mail.ParseAddress(from); err == nil {
		return a.Address
	}
	if i := strings.LastIndex(from, "<"); i >= 0 {
		if j := strings.LastIndex(from, ">"); j > i {
			return strings.TrimSpace(from[i+1 : j])
		}
	}
	return strings.TrimSpace(from)
}

type plainAuth struct {
	username string
	password string
}

func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

func (a *plainAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}
