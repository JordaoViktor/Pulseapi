package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func baseEnv() map[string]string {
	return map[string]string{
		"APP_ENV":                 "development",
		"DATABASE_URL":            "postgres://u:secret@localhost:5432/pulseapi?sslmode=disable",
		"QUEUE_DRIVER":            "postgres",
		"ENCRYPTION_KEY_BASE64":   base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"ADMIN_EMAIL":             "admin@example.test",
		"ADMIN_PASSWORD":          "a-very-long-dev-password",
		"PUBLIC_APP_URL":          "http://localhost:3000",
		"SMTP_PORT":               "1025",
		"WORKER_CONCURRENCY":      "4",
		"SCHEDULER_TICK":          "500ms",
		"CHECK_RETENTION_DAYS":    "30",
		"INCIDENT_RETENTION_DAYS": "90",
	}
}

func loader(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadValid(t *testing.T) {
	c, err := Load(loader(baseEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.MinIntervalSeconds() != 30 {
		t.Fatalf("expected min interval 30, got %d", c.MinIntervalSeconds())
	}
	if !c.IsAllowedOrigin("http://localhost:3000") {
		t.Fatal("expected public app origin allowed")
	}
}

func TestLoadRejectsPlaceholders(t *testing.T) {
	cases := map[string]func(m map[string]string){
		"db placeholder":    func(m map[string]string) { m["DATABASE_URL"] = "postgres://pulseapi:CHANGE_ME@postgres:5432/pulseapi" },
		"admin placeholder": func(m map[string]string) { m["ADMIN_PASSWORD"] = "CHANGE_ME_PASSWORD" },
		"encryption wrong": func(m map[string]string) {
			m["ENCRYPTION_KEY_BASE64"] = base64.StdEncoding.EncodeToString([]byte("short"))
		},
		"bad queue driver":    func(m map[string]string) { m["QUEUE_DRIVER"] = "kafka" },
		"redis missing url":   func(m map[string]string) { m["QUEUE_DRIVER"] = "redis" },
		"bad concurrency":     func(m map[string]string) { m["WORKER_CONCURRENCY"] = "0" },
		"short tick":          func(m map[string]string) { m["SCHEDULER_TICK"] = "10ms" },
		"weak admin password": func(m map[string]string) { m["ADMIN_PASSWORD"] = "short" },
		"demo host ip":        func(m map[string]string) { m["DEMO_ALLOWED_HOSTS"] = "127.0.0.1:9100" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := baseEnv()
			mutate(m)
			if _, err := Load(loader(m)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestProductionRejectsDemoAndInsecure(t *testing.T) {
	cases := map[string]func(m map[string]string){
		"demo allowlist": func(m map[string]string) { m["DEMO_ALLOWED_HOSTS"] = "demo-targets:9100" },
		"http app url":   func(m map[string]string) { m["PUBLIC_APP_URL"] = "http://pulse.example.com" },
		"test intervals": func(m map[string]string) { m["ALLOW_TEST_INTERVALS"] = "true" },
		"db ssl disable": func(m map[string]string) { m["DATABASE_URL"] = "postgres://u:p@db:5432/pulseapi?sslmode=disable" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := baseEnv()
			m["APP_ENV"] = "production"
			m["PUBLIC_APP_URL"] = "https://pulse.example.com"
			m["DATABASE_URL"] = "postgres://u:p@db:5432/pulseapi?sslmode=require"
			mutate(m)
			if _, err := Load(loader(m)); err == nil {
				t.Fatal("expected production validation error")
			}
		})
	}
}

func TestProductionValid(t *testing.T) {
	m := baseEnv()
	m["APP_ENV"] = "production"
	m["PUBLIC_APP_URL"] = "https://pulse.example.com"
	m["DATABASE_URL"] = "postgres://u:p@db:5432/pulseapi?sslmode=require"
	if _, err := Load(loader(m)); err != nil {
		t.Fatalf("expected valid production config, got %v", err)
	}
}
