//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/probe"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/JordaoViktor/pulseapi/backend/internal/worker"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
)

type staticResolver map[string][]net.IPAddr

func (s staticResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if ips, ok := s[host]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host}
}

type recordingSender struct {
	mu   sync.Mutex
	msgs []notifications.Message
}

func (s *recordingSender) Send(_ context.Context, _ string, _ notifications.ChannelConfig, msg notifications.Message) error {
	s.mu.Lock()
	s.msgs = append(s.msgs, msg)
	s.mu.Unlock()
	return nil
}

func (s *recordingSender) snapshot() []notifications.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]notifications.Message{}, s.msgs...)
}

// TestWorkerPipelineEndToEnd runs the real scheduler, worker pool, probe, incident engine,
// outbox dispatcher and delivery loop against PostgreSQL with a mocked HTTP target.
func TestWorkerPipelineEndToEnd(t *testing.T) {
	store, _ := openStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Now().UTC()
	cfg := testConfig(store)
	cfg.QueueDriver = "postgres"

	var failing atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	policy := &ssrf.Policy{
		Resolver:         staticResolver{"demo-targets": {{IP: net.ParseIP("172.18.0.9")}}},
		DemoAllowedHosts: map[string]struct{}{"demo-targets:9100": {}},
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, u.Host)
		},
	}

	// Channel + binding for notification delivery through the outbox.
	rawCfg, _ := json.Marshal(notifications.SMTPConfig{To: []string{"oncall@example.test"}})
	cipher, nonce, _ := notifications.EncryptConfig(cfg.EncryptionKey, rawCfg)
	ch := postgres.StoredChannel{Type: "smtp", Name: "Oncall", Enabled: true, Cipher: cipher, Nonce: nonce, KeyVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateChannel(ctx, &ch, now); err != nil {
		t.Fatal(err)
	}

	m := &domainMonitorForTest{}
	m.create(t, store, ch.ID)

	sender := &recordingSender{}
	metrics := observability.NewMetrics(prometheus.NewRegistry())
	w := &worker.Worker{
		Cfg: cfg, Store: store, Metrics: metrics, Bus: realtime.NewMemoryBus(), Queue: nil,
		Prober: probe.New(policy), Sender: sender,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ID: "it-worker",
	}
	go func() { _ = w.Run(ctx) }()

	waitFor := func(desc string, timeout time.Duration, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	// 1. Healthy probe persists a scheduled result and marks the monitor operational.
	waitFor("healthy check result", 8*time.Second, func() bool {
		var n int
		_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM check_results WHERE monitor_id=$1 AND success=true`, m.ID).Scan(&n)
		return n >= 1
	})
	mon, err := store.GetMonitor(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mon.State != "operational" {
		t.Fatalf("expected operational after healthy probe, got %s", mon.State)
	}

	// 2. Induce failure; because failure_threshold=1, next due slot opens an incident and sends one opening alert.
	failing.Store(true)
	triggerDue := func() {
		_, _ = store.Pool.Exec(ctx, `UPDATE monitors SET next_check_at = NOW() - INTERVAL '1 second' WHERE id=$1 AND enabled`, m.ID)
	}
	waitFor("incident opened", 10*time.Second, func() bool {
		triggerDue()
		var n int
		_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM incidents WHERE monitor_id=$1 AND resolved_at IS NULL`, m.ID).Scan(&n)
		return n >= 1
	})
	waitFor("opening notification delivered", 8*time.Second, func() bool {
		var status string
		err := store.Pool.QueryRow(ctx, `SELECT status FROM notification_deliveries WHERE event_type='incident.opened' ORDER BY created_at DESC LIMIT 1`).Scan(&status)
		return err == nil && status == "sent"
	})
	// Additional failing checks must not create more opening alerts.
	for i := 0; i < 2; i++ {
		triggerDue()
		time.Sleep(400 * time.Millisecond)
	}
	var openingDeliveries int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries WHERE event_type='incident.opened'`).Scan(&openingDeliveries)
	if openingDeliveries != 1 {
		t.Fatalf("expected one opening alert delivery, got %d", openingDeliveries)
	}

	// 3. Restore target; recovery_threshold=1 resolves the incident and sends a recovery alert.
	failing.Store(false)
	waitFor("incident resolved", 10*time.Second, func() bool {
		triggerDue()
		var n int
		_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM incidents WHERE monitor_id=$1 AND resolved_at IS NOT NULL AND resolution_reason='recovered'`, m.ID).Scan(&n)
		return n >= 1
	})
	waitFor("recovery notification delivered", 8*time.Second, func() bool {
		var status string
		err := store.Pool.QueryRow(ctx, `SELECT status FROM notification_deliveries WHERE event_type='incident.resolved' ORDER BY created_at DESC LIMIT 1`).Scan(&status)
		return err == nil && status == "sent"
	})
	msgs := sender.snapshot()
	if len(msgs) < 2 {
		t.Fatalf("expected at least 2 notification messages, got %d", len(msgs))
	}
	subjects := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		subjects = append(subjects, msg.Subject)
	}
	joined := strings.Join(subjects, " | ")
	if !strings.Contains(joined, "[DOWN]") || !strings.Contains(joined, "[RESOLVED]") {
		t.Fatalf("expected opening and recovery messages, got %q", joined)
	}

	// 4. Manual check again after cooldown: excluded from scheduled incident logic.
	mcTime := time.Now().UTC()
	if _, _, err := store.CreateManualJob(ctx, m.ID, mcTime, time.Second, ""); err != nil {
		t.Fatal(err)
	}
	waitFor("manual check result", 6*time.Second, func() bool {
		var n int
		_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM check_results WHERE monitor_id=$1 AND source='manual'`, m.ID).Scan(&n)
		return n >= 1
	})
	_ = uuid.NewString()
}

type domainMonitorForTest struct {
	ID string
}

func (m *domainMonitorForTest) create(t *testing.T, store *postgres.Store, channelID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	mon := &postgres.MonitorSeed{
		Name: "Mock Target", URL: "http://demo-targets:9100/health", Method: "GET",
		IntervalSeconds: 30, TimeoutMs: 5000, ExpectedStatusMin: 200, ExpectedStatusMax: 299, Enabled: true,
	}
	if err := store.CreateDemoMonitor(ctx, mon, []string{channelID}, now); err != nil {
		t.Fatal(err)
	}
	// Lower thresholds for deterministic fast transitions in this test.
	if _, err := store.Pool.Exec(ctx, `UPDATE monitors SET failure_threshold=1, recovery_threshold=1, next_check_at=$2 WHERE id=$1`, mon.ID, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	m.ID = mon.ID
}
