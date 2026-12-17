package notifications

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
)

type Message struct {
	Subject string
	Body    string
}

type Sender interface {
	Send(ctx context.Context, channelType string, cfg ChannelConfig, msg Message) error
}

type SMTPOptions struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

type SMTPSender struct {
	Opts SMTPOptions
}

func (s *SMTPSender) Send(ctx context.Context, channelType string, cfg ChannelConfig, msg Message) error {
	if channelType != "smtp" {
		return &DeliveryError{Permanent: true, Err: errors.New("not an smtp channel")}
	}
	if s.Opts.Host == "" {
		return &DeliveryError{Permanent: true, Err: errors.New("SMTP is not configured by the operator")}
	}
	if len(cfg.To) == 0 {
		return &DeliveryError{Permanent: true, Err: errors.New("no recipients")}
	}
	from := s.Opts.From
	fromAddr, err := mail.ParseAddress(from)
	if err != nil {
		return &DeliveryError{Permanent: true, Err: errors.New("operator SMTP_FROM is invalid")}
	}
	subject := msg.Subject
	if cfg.SubjectPrefix != "" {
		subject = "[" + cfg.SubjectPrefix + "] " + subject
	}
	to := make([]string, 0, len(cfg.To))
	for _, addr := range cfg.To {
		to = append(to, addr)
	}
	var b strings.Builder
	b.WriteString("From: " + fromAddr.String() + "\r\n")
	b.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	b.WriteString("Subject: " + sanitizeHeader(subject) + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(msg.Body)
	b.WriteString("\r\n")

	addr := net.JoinHostPort(s.Opts.Host, strconv.Itoa(s.Opts.Port))
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return &DeliveryError{Err: fmt.Errorf("smtp dial: %w", err)}
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	c, err := smtp.NewClient(conn, s.Opts.Host)
	if err != nil {
		_ = conn.Close()
		return &DeliveryError{Err: fmt.Errorf("smtp greeting: %w", err)}
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: s.Opts.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return &DeliveryError{Err: fmt.Errorf("smtp starttls: %w", err)}
		}
	}
	if s.Opts.Username != "" {
		auth := smtp.PlainAuth("", s.Opts.Username, s.Opts.Password, s.Opts.Host)
		if err := c.Auth(auth); err != nil {
			return &DeliveryError{Permanent: true, Err: fmt.Errorf("smtp auth: %w", err)}
		}
	}
	if err := c.Mail(fromAddr.Address); err != nil {
		return &DeliveryError{Permanent: true, Err: fmt.Errorf("smtp mail from: %w", err)}
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return &DeliveryError{Permanent: true, Err: fmt.Errorf("smtp rcpt: %w", err)}
		}
	}
	w, err := c.Data()
	if err != nil {
		return &DeliveryError{Err: fmt.Errorf("smtp data: %w", err)}
	}
	if _, err := w.Write([]byte(b.String())); err != nil {
		return &DeliveryError{Err: fmt.Errorf("smtp write: %w", err)}
	}
	if err := w.Close(); err != nil {
		return &DeliveryError{Err: fmt.Errorf("smtp send: %w", err)}
	}
	_ = c.Quit()
	return nil
}

func sanitizeHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

type WebhookSender struct {
	Policy *ssrf.Policy
	// Client overrides the SSRF-safe client in unit tests only.
	Client *http.Client
}

func (s *WebhookSender) Send(ctx context.Context, channelType string, cfg ChannelConfig, msg Message) error {
	if channelType != "slack" && channelType != "discord" {
		return &DeliveryError{Permanent: true, Err: errors.New("not a webhook channel")}
	}
	var payload []byte
	var err error
	switch channelType {
	case "slack":
		payload, err = json.Marshal(map[string]string{"text": msg.Body})
	case "discord":
		payload, err = json.Marshal(map[string]string{"content": msg.Body})
	}
	if err != nil {
		return &DeliveryError{Permanent: true, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.WebhookURL, strings.NewReader(string(payload)))
	if err != nil {
		return &DeliveryError{Permanent: true, Err: errors.New("invalid webhook configuration")}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PulseAPI/1.0")
	client := s.Client
	if client == nil {
		if s.Policy == nil {
			return &DeliveryError{Permanent: true, Err: errors.New("webhook sender policy missing")}
		}
		transport := s.Policy.NewTransport()
		defer transport.CloseIdleConnections()
		client = &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("webhook redirects are not allowed")
			},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return &DeliveryError{Err: errors.New("webhook request failed")}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	ra := parseRetryAfter(resp.Header.Get("Retry-After"))
	if resp.StatusCode == http.StatusTooManyRequests {
		return &DeliveryError{RetryAfter: ra, Err: fmt.Errorf("webhook rate limited (429)")}
	}
	if resp.StatusCode >= 500 {
		return &DeliveryError{RetryAfter: ra, Err: fmt.Errorf("webhook server error (%d)", resp.StatusCode)}
	}
	return &DeliveryError{Permanent: true, Err: fmt.Errorf("webhook rejected (%d)", resp.StatusCode)}
}

func parseRetryAfter(raw string) int {
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 0 {
		if n > 60 {
			n = 60
		}
		return n
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := int(time.Until(t).Seconds())
		if d < 0 {
			return 0
		}
		if d > 60 {
			return 60
		}
		return d
	}
	return 0
}

// ValidateChannel validates a channel type and config, returning a normalized config.
func ValidateChannel(channelType string, cfg ChannelConfig) (ChannelConfig, error) {
	switch channelType {
	case "smtp":
		if len(cfg.To) == 0 || len(cfg.To) > 10 {
			return cfg, errors.New("smtp channel requires 1-10 recipients")
		}
		clean := make([]string, 0, len(cfg.To))
		for _, addr := range cfg.To {
			parsed, err := mail.ParseAddress(strings.TrimSpace(addr))
			if err != nil || parsed.Address != strings.TrimSpace(addr) {
				return cfg, fmt.Errorf("invalid recipient address")
			}
			clean = append(clean, parsed.Address)
		}
		cfg.To = clean
		if len(cfg.SubjectPrefix) > 60 {
			return cfg, errors.New("subject prefix too long")
		}
		return cfg, nil
	case "slack":
		return cfg, validateWebhook(cfg.WebhookURL, "slack")
	case "discord":
		return cfg, validateWebhook(cfg.WebhookURL, "discord")
	default:
		return cfg, errors.New("channel type must be smtp, slack or discord")
	}
}

func validateWebhook(raw, provider string) error {
	if raw == "" || len(raw) > 1024 {
		return errors.New("webhook URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("invalid webhook URL")
	}
	if u.Scheme != "https" {
		return errors.New("webhook URL must use https")
	}
	if u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return errors.New("webhook URL must not contain credentials, query or fragment")
	}
	if u.Port() != "" && u.Port() != "443" {
		return errors.New("webhook URL must use the default https port")
	}
	host := strings.ToLower(u.Hostname())
	switch provider {
	case "slack":
		if host != "hooks.slack.com" {
			return errors.New("Slack webhooks must use hooks.slack.com")
		}
		if !strings.HasPrefix(u.Path, "/services/") || len(strings.Split(strings.TrimPrefix(u.Path, "/services/"), "/")) < 3 {
			return errors.New("invalid Slack webhook path")
		}
	case "discord":
		if host != "discord.com" && host != "discordapp.com" {
			return errors.New("Discord webhooks must use discord.com")
		}
		parts := strings.Split(strings.TrimPrefix(u.Path, "/api/webhooks/"), "/")
		if !strings.HasPrefix(u.Path, "/api/webhooks/") || len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return errors.New("invalid Discord webhook path")
		}
	}
	return nil
}
