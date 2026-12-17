package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv                string
	HTTPAddr              string
	WorkerMetricsAddr     string
	PublicAppURL          string
	CORSAllowedOrigins    []string
	DatabaseURL           string
	RedisURL              string
	QueueDriver           string
	WorkerConcurrency     int
	SchedulerTick         time.Duration
	CheckRetentionDays    int
	IncidentRetentionDays int
	AllowTestIntervals    bool
	AdminEmail            string
	AdminPassword         string
	EncryptionKey         []byte
	SessionTTL            time.Duration
	SMTPHost              string
	SMTPPort              int
	SMTPUsername          string
	SMTPPassword          string
	SMTPFrom              string
	OTELEndpoint          string
	OTELServiceName       string
	OTELSampleRatio       float64
	DemoAllowedHosts      map[string]struct{}
}

const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvProduction  = "production"
)

func placeholders() []string {
	return []string{"CHANGE_ME", "GENERATE_32_RANDOM_BYTES_BASE64", "REPLACE_ME"}
}

func hasPlaceholder(v string) bool {
	upper := strings.ToUpper(v)
	for _, p := range placeholders() {
		if strings.Contains(upper, p) {
			return true
		}
	}
	return false
}

func Load(lookup func(string) string) (*Config, error) {
	get := func(k, def string) string {
		if lookup == nil {
			return def
		}
		v := strings.TrimSpace(lookup(k))
		if v == "" {
			return def
		}
		return v
	}
	c := &Config{
		AppEnv:            strings.ToLower(get("APP_ENV", EnvDevelopment)),
		HTTPAddr:          get("HTTP_ADDR", ":8080"),
		WorkerMetricsAddr: get("WORKER_METRICS_ADDR", ":9091"),
		PublicAppURL:      strings.TrimRight(get("PUBLIC_APP_URL", "http://localhost:3000"), "/"),
		DatabaseURL:       get("DATABASE_URL", ""),
		RedisURL:          get("REDIS_URL", ""),
		QueueDriver:       strings.ToLower(get("QUEUE_DRIVER", "postgres")),
		AdminEmail:        strings.ToLower(get("ADMIN_EMAIL", "")),
		AdminPassword:     get("ADMIN_PASSWORD", ""),
		SMTPHost:          get("SMTP_HOST", ""),
		SMTPUsername:      get("SMTP_USERNAME", ""),
		SMTPPassword:      get("SMTP_PASSWORD", ""),
		SMTPFrom:          get("SMTP_FROM", "PulseAPI <pulseapi@example.test>"),
		OTELEndpoint:      get("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		OTELServiceName:   get("OTEL_SERVICE_NAME", "pulseapi"),
	}

	var err error
	if c.WorkerConcurrency, err = parseInt(get("WORKER_CONCURRENCY", "10"), 1, 128); err != nil {
		return nil, fmt.Errorf("WORKER_CONCURRENCY: %w", err)
	}
	if c.SchedulerTick, err = time.ParseDuration(get("SCHEDULER_TICK", "1s")); err != nil {
		return nil, fmt.Errorf("SCHEDULER_TICK: %w", err)
	}
	if c.CheckRetentionDays, err = parseInt(get("CHECK_RETENTION_DAYS", "30"), 1, 3650); err != nil {
		return nil, fmt.Errorf("CHECK_RETENTION_DAYS: %w", err)
	}
	if c.IncidentRetentionDays, err = parseInt(get("INCIDENT_RETENTION_DAYS", "90"), 1, 3650); err != nil {
		return nil, fmt.Errorf("INCIDENT_RETENTION_DAYS: %w", err)
	}
	if c.SMTPPort, err = parseInt(get("SMTP_PORT", "1025"), 1, 65535); err != nil {
		return nil, fmt.Errorf("SMTP_PORT: %w", err)
	}
	if c.SessionTTL, err = time.ParseDuration(get("SESSION_TTL_HOURS", "168") + "h"); err != nil {
		return nil, fmt.Errorf("SESSION_TTL_HOURS: %w", err)
	}
	c.AllowTestIntervals = get("ALLOW_TEST_INTERVALS", "false") == "true"
	c.OTELSampleRatio, err = strconv.ParseFloat(get("OTEL_TRACES_SAMPLER_RATIO", "1.0"), 64)
	if err != nil || c.OTELSampleRatio < 0 || c.OTELSampleRatio > 1 {
		return nil, errors.New("OTEL_TRACES_SAMPLER_RATIO must be between 0 and 1")
	}

	allowed := []string{}
	for _, o := range strings.Split(get("CORS_ALLOWED_ORIGINS", c.PublicAppURL), ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS: invalid origin %q", o)
		}
		allowed = append(allowed, u.Scheme+"://"+u.Host)
	}
	c.CORSAllowedOrigins = allowed

	c.DemoAllowedHosts = map[string]struct{}{}
	for _, entry := range strings.Split(get("DEMO_ALLOWED_HOSTS", ""), ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		host, port, err := net.SplitHostPort(entry)
		if err != nil || host == "" || port == "" {
			return nil, fmt.Errorf("DEMO_ALLOWED_HOSTS: %q must be host:port", entry)
		}
		if net.ParseIP(host) != nil {
			return nil, fmt.Errorf("DEMO_ALLOWED_HOSTS: %q must use a named demo host, not an IP", entry)
		}
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("DEMO_ALLOWED_HOSTS: %q has invalid port", entry)
		}
		c.DemoAllowedHosts[entry] = struct{}{}
	}

	if raw := get("ENCRYPTION_KEY_BASE64", ""); raw != "" {
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, errors.New("ENCRYPTION_KEY_BASE64 must be valid base64")
		}
		c.EncryptionKey = decoded
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) Validate() error {
	if c.AppEnv != EnvDevelopment && c.AppEnv != EnvTest && c.AppEnv != EnvProduction {
		return fmt.Errorf("APP_ENV must be development, test or production (got %q)", c.AppEnv)
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return errors.New("DATABASE_URL is required")
	}
	if hasPlaceholder(c.DatabaseURL) {
		return errors.New("DATABASE_URL still contains a placeholder")
	}
	if c.QueueDriver != "postgres" && c.QueueDriver != "redis" {
		return errors.New("QUEUE_DRIVER must be postgres or redis")
	}
	if c.QueueDriver == "redis" && strings.TrimSpace(c.RedisURL) == "" {
		return errors.New("REDIS_URL is required when QUEUE_DRIVER=redis")
	}
	if c.WorkerConcurrency < 1 || c.WorkerConcurrency > 128 {
		return errors.New("WORKER_CONCURRENCY must be between 1 and 128")
	}
	if c.SchedulerTick < 100*time.Millisecond {
		return errors.New("SCHEDULER_TICK must be at least 100ms")
	}
	if len(c.EncryptionKey) != 32 {
		return errors.New("ENCRYPTION_KEY_BASE64 must decode to exactly 32 bytes")
	}
	if !strings.Contains(c.AdminEmail, "@") || strings.TrimSpace(c.AdminEmail) == "" {
		return errors.New("ADMIN_EMAIL must be a valid email address")
	}
	if len(c.AdminPassword) < 12 || hasPlaceholder(c.AdminPassword) {
		return errors.New("ADMIN_PASSWORD must be at least 12 characters and not a placeholder")
	}
	if strings.Contains(c.AdminPassword, "CHANGE_ME") {
		return errors.New("ADMIN_PASSWORD is still a placeholder")
	}
	if c.SessionTTL < time.Hour || c.SessionTTL > 365*24*time.Hour {
		return errors.New("SESSION_TTL_HOURS out of range")
	}
	u, err := url.Parse(c.PublicAppURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("PUBLIC_APP_URL must be an absolute http(s) URL")
	}
	if c.AppEnv == EnvProduction {
		if len(c.DemoAllowedHosts) > 0 {
			return errors.New("DEMO_ALLOWED_HOSTS must be empty in production")
		}
		if c.AllowTestIntervals {
			return errors.New("ALLOW_TEST_INTERVALS must be false in production")
		}
		if u.Scheme != "https" {
			return errors.New("PUBLIC_APP_URL must use https in production")
		}
		if strings.Contains(c.DatabaseURL, "sslmode=disable") {
			return errors.New("DATABASE_URL must enable TLS (sslmode) in production")
		}
	}
	return nil
}

func parseInt(raw string, min, max int) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errors.New("invalid integer")
	}
	if n < min || n > max {
		return 0, fmt.Errorf("must be between %d and %d", min, max)
	}
	return n, nil
}

func (c *Config) SecureCookies() bool {
	return strings.HasPrefix(c.PublicAppURL, "https://")
}

func (c *Config) MinIntervalSeconds() int {
	if c.AllowTestIntervals {
		return 5
	}
	return 30
}

func (c *Config) IsAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	for _, o := range c.CORSAllowedOrigins {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}
