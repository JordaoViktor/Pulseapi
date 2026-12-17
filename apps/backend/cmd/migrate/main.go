package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/JordaoViktor/pulseapi/backend/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	cmd := "up"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "up", "down", "status":
		if err := runGoose(cfg.DatabaseURL, cmd); err != nil {
			fmt.Fprintf(os.Stderr, "migration error: %v\n", err)
			os.Exit(1)
		}
	case "seed-demo":
		if err := seedDemo(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "seed error: %v\n", err)
			os.Exit(1)
		}
	case "rotate-key":
		if err := rotateKeys(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "rotate-key error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: migrate [up|down|status|seed-demo|rotate-key]\n")
		os.Exit(2)
	}
}

func runGoose(databaseURL, cmd string) error {
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	switch cmd {
	case "up":
		err = goose.Up(db, ".")
	case "down":
		err = goose.Down(db, ".")
	case "status":
		err = goose.Status(db, ".")
	}
	if err == nil {
		fmt.Printf("migrations %s complete\n", cmd)
	}
	return err
}

func rotateKeys(cfg *config.Config) error {
	rawOld := strings.TrimSpace(os.Getenv("OLD_ENCRYPTION_KEY_BASE64"))
	if rawOld == "" {
		return fmt.Errorf("OLD_ENCRYPTION_KEY_BASE64 is required and must decode to 32 bytes")
	}
	var oldKeys [][]byte
	for _, part := range strings.Split(rawOld, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(part)
		if err != nil || len(key) != 32 {
			return fmt.Errorf("OLD_ENCRYPTION_KEY_BASE64 must contain base64 32-byte keys")
		}
		oldKeys = append(oldKeys, key)
	}
	if len(oldKeys) == 0 {
		return fmt.Errorf("no old encryption key provided")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	rotated, skipped, err := store.RotateChannelKeys(ctx, oldKeys, cfg.EncryptionKey, time.Now().UTC())
	if err != nil {
		return err
	}
	fmt.Printf("rotated %d channel(s), skipped %d already using the new key\n", rotated, skipped)
	return nil
}

func seedDemo(cfg *config.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	// Demo channel (SMTP -> local Mailpit). Channel credentials are encrypted at rest.
	channels, err := store.ListChannels(ctx)
	if err != nil {
		return err
	}
	var smtpChannelID string
	for _, ch := range channels {
		if ch.Name == "Demo Email (Mailpit)" {
			smtpChannelID = ch.ID
			break
		}
	}
	if smtpChannelID == "" {
		raw, _ := json.Marshal(notifications.SMTPConfig{To: []string{"demo-oncall@example.test"}, SubjectPrefix: "Demo"})
		cipher, nonce, err := notifications.EncryptConfig(cfg.EncryptionKey, raw)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		ch := postgres.StoredChannel{
			Type: "smtp", Name: "Demo Email (Mailpit)", Enabled: true, Cipher: cipher, Nonce: nonce,
			KeyVersion: 1, CreatedAt: now, UpdatedAt: now,
		}
		if err := store.CreateChannel(ctx, &ch, now); err != nil {
			return err
		}
		smtpChannelID = ch.ID
	}

	existing, err := store.ListMonitors(ctx, "Demo:", "")
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		fmt.Printf("demo seed already present (%d demo monitors); nothing to do\n", len(existing))
		return nil
	}
	now := time.Now().UTC()
	defs := []struct {
		name string
		url  string
	}{
		{"Demo: Healthy API", "http://demo-targets:9100/healthy"},
		{"Demo: Slow API", "http://demo-targets:9100/slow"},
		{"Demo: Controllable Failure API", "http://demo-targets:9100/controllable"},
	}
	ids := []string{}
	for _, d := range defs {
		m := &postgres.MonitorSeed{
			Name: d.name, URL: d.url, Method: "GET", IntervalSeconds: 30, TimeoutMs: 5000,
			ExpectedStatusMin: 200, ExpectedStatusMax: 299, Enabled: true,
		}
		if err := store.CreateDemoMonitor(ctx, m, []string{smtpChannelID}, now); err != nil {
			return err
		}
		ids = append(ids, m.ID)
	}
	page := &postgres.StatusPage{
		Slug: "demo-status", Title: "PulseAPI Demo Status", Enabled: true,
		Monitors: []postgres.StatusMonitor{
			{MonitorID: ids[0], Label: "Healthy API"},
			{MonitorID: ids[1], Label: "Slow API"},
			{MonitorID: ids[2], Label: "Controllable Failure API"},
		},
	}
	if err := store.UpsertStatusPage(ctx, page, now); err != nil {
		return err
	}
	fmt.Printf("seeded 3 demo monitors, 1 SMTP channel and public status page /status/demo-status\n")
	return nil
}
