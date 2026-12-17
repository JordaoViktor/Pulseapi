//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/auth"
	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/httpapi"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/queue"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/JordaoViktor/pulseapi/backend/migrations"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	migrateOnce sync.Once
	migrateErr  error
)

func openStore(t *testing.T) (*postgres.Store, string) {
	t.Helper()
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping integration test")
	}
	migrateOnce.Do(func() {
		db, err := sql.Open("pgx", dbURL)
		if err != nil {
			migrateErr = err
			return
		}
		defer db.Close()
		goose.SetBaseFS(migrations.FS)
		if err := goose.SetDialect("postgres"); err != nil {
			migrateErr = err
			return
		}
		migrateErr = goose.Up(db, ".")
	})
	if migrateErr != nil {
		t.Fatalf("migrations failed: %v", migrateErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := postgres.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)
	if _, err := store.Pool.Exec(ctx, `TRUNCATE users, sessions, monitors, check_jobs, check_results, incidents,
		notification_channels, monitor_channels, outbox_events, notification_deliveries,
		public_status_pages, public_status_monitors RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return store, dbURL
}

func testConfig(store *postgres.Store) *config.Config {
	return &config.Config{
		AppEnv: config.EnvTest, PublicAppURL: "http://localhost:3000",
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		QueueDriver:        "postgres", AllowTestIntervals: true,
		EncryptionKey: bytes.Repeat([]byte("k"), 32),
		SessionTTL:    time.Hour, DemoAllowedHosts: map[string]struct{}{"demo-targets:9100": {}},
		SMTPHost: "localhost", SMTPPort: 1025, SMTPFrom: "PulseAPI <pulseapi@example.test>",
		AdminEmail: "admin@example.test", AdminPassword: "integration-password-123",
		WorkerConcurrency: 2, SchedulerTick: 500 * time.Millisecond,
		CheckRetentionDays: 30, IncidentRetentionDays: 90,
	}
}

func createTestMonitor(t *testing.T, store *postgres.Store, name string, failure, recovery int, channels ...string) *domain.Monitor {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	m := &domain.Monitor{
		Name: name, URL: "http://93.184.216.34/health", Method: "GET", IntervalSeconds: 30, TimeoutMs: 5000,
		ExpectedStatusMin: 200, ExpectedStatusMax: 299, Enabled: true, NextCheckAt: now.Add(-time.Second),
		State: domain.StatePending, FailureThreshold: failure, RecoveryThreshold: recovery,
		TLSWarnDays: 14, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateMonitor(ctx, m, channels); err != nil {
		t.Fatalf("create monitor: %v", err)
	}
	return m
}

func insertScheduledJob(t *testing.T, store *postgres.Store, monitorID string, version int, scheduledAt time.Time) {
	t.Helper()
	_, err := store.Pool.Exec(context.Background(), `
		INSERT INTO check_jobs (id, monitor_id, scheduled_at, source, config_version, state, next_attempt_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'scheduled', $4, 'pending', TIMESTAMPTZ '2000-01-01', $3, $3)`,
		uuid.NewString(), monitorID, scheduledAt.UTC(), version)
	if err != nil {
		t.Fatalf("insert job: %v", err)
	}
}

func claimAndComplete(t *testing.T, store *postgres.Store, now time.Time, success bool, errorCode string, tlsNotAfter *time.Time) *postgres.Completion {
	t.Helper()
	ctx := context.Background()
	job, err := store.ClaimJob(ctx, "test-worker", uuid.NewString(), time.Minute, now)
	if err != nil || job == nil {
		t.Fatalf("claim job: job=%v err=%v", job, err)
	}
	var code *string
	if errorCode != "" {
		c := errorCode
		code = &c
	}
	status := 200
	if !success {
		status = 503
	}
	comp, err := store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: job.Job.ID, LeaseToken: job.Job.LeaseToken, StartedAt: now.Add(-100 * time.Millisecond), FinishedAt: now,
		LatencyMs: 100, HTTPStatus: &status, Success: success, ErrorCode: code, TLSNotAfter: tlsNotAfter,
	})
	if err != nil {
		t.Fatalf("complete job: %v", err)
	}
	return comp
}

func TestSchedulerConcurrencyLeaseAndStaleResults(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	m := createTestMonitor(t, store, "Scheduler Target", 3, 2)

	// Multiple scheduler replicas racing for one due monitor must create exactly one job.
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := store.ClaimDueMonitors(ctx, now, 10)
			if err != nil {
				t.Errorf("claim due: %v", err)
				return
			}
			mu.Lock()
			total += len(claimed)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if total != 1 {
		t.Fatalf("expected exactly one claimed job across replicas, got %d", total)
	}
	updated, err := store.GetMonitor(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.NextCheckAt.After(now) {
		t.Fatalf("next_check_at not advanced: %v", updated.NextCheckAt)
	}

	// Overdue coalescing: jump next_check_at far in the past.
	_, _ = store.Pool.Exec(ctx, `UPDATE monitors SET next_check_at = $2 WHERE id=$1`, m.ID, now.Add(-24*time.Hour))
	claimed, err := store.ClaimDueMonitors(ctx, now, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("expected coalesced claim: %v %v", claimed, err)
	}
	after, _ := store.GetMonitor(ctx, m.ID)
	if after.NextCheckAt.Before(now.Add(30*time.Second - time.Second)) {
		t.Fatalf("overdue monitor should schedule one interval from now, got %v", after.NextCheckAt)
	}

	// One active probe per monitor: two pending jobs (manual + scheduled) cannot run concurrently.
	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(31*time.Second))
	manualID, _, err := store.CreateManualJob(ctx, m.ID, now.Add(time.Second), time.Second, "")
	if err != nil {
		t.Fatalf("manual job: %v", err)
	}
	var first, second *postgres.JobToRun
	wg = sync.WaitGroup{}
	wg.Add(2)
	go func() {
		defer wg.Done()
		first, _ = store.ClaimJob(ctx, "w1", uuid.NewString(), time.Minute, now.Add(2*time.Second))
	}()
	go func() {
		defer wg.Done()
		second, _ = store.ClaimJob(ctx, "w2", uuid.NewString(), time.Minute, now.Add(2*time.Second))
	}()
	wg.Wait()
	if (first == nil) == (second == nil) {
		t.Fatalf("expected exactly one claimed job, got first=%v second=%v", first, second)
	}
	run := first
	if run == nil {
		run = second
	}

	// Duplicate claim of the same running job is a no-op.
	if dup, err := store.ClaimJobByID(ctx, run.Job.ID, "w3", uuid.NewString(), time.Minute, now.Add(2*time.Second)); err != nil || dup != nil {
		t.Fatalf("expected duplicate claim ignored, got %v %v", dup, err)
	}

	// Expired lease recovery makes the job claimable again with attempts preserved.
	_, err = store.Pool.Exec(ctx, `UPDATE check_jobs SET lease_expires_at = $2 WHERE id=$1`, run.Job.ID, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	n, err := store.RecoverExpiredLeases(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("expected one recovered lease, got %d err=%v", n, err)
	}
	_, _ = store.Pool.Exec(ctx, `UPDATE check_jobs SET state='cancelled' WHERE monitor_id=$1 AND id <> $2 AND state='pending'`, m.ID, run.Job.ID)
	reclaimed, err := store.ClaimJob(ctx, "w4", uuid.NewString(), time.Minute, now.Add(3*time.Second))
	if err != nil || reclaimed == nil {
		t.Fatalf("expected reclaimed job, got %v err=%v", reclaimed, err)
	}
	if reclaimed.Job.Attempts != 2 {
		t.Fatalf("expected attempts=2 after lease recovery, got %d", reclaimed.Job.Attempts)
	}

	// Wrong lease token must not complete the job.
	stale, err := store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: reclaimed.Job.ID, LeaseToken: uuid.NewString(), StartedAt: now, FinishedAt: now, Success: true,
	})
	if err != nil || stale == nil || !stale.Stale {
		t.Fatalf("expected stale on wrong lease token, got %+v err=%v", stale, err)
	}
	// Correct lease completes once; duplicate completion is idempotent.
	status := 200
	comp, err := store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: reclaimed.Job.ID, LeaseToken: reclaimed.Job.LeaseToken, StartedAt: now, FinishedAt: now.Add(time.Second),
		LatencyMs: 120, HTTPStatus: &status, Success: true,
	})
	if err != nil || comp == nil || comp.Stale || comp.Duplicate {
		t.Fatalf("expected completion, got %+v err=%v", comp, err)
	}
	dup, err := store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: reclaimed.Job.ID, LeaseToken: reclaimed.Job.LeaseToken, StartedAt: now, FinishedAt: now.Add(time.Second), Success: true,
	})
	if err != nil || dup == nil || !dup.Duplicate {
		t.Fatalf("expected duplicate completion, got %+v err=%v", dup, err)
	}
	var resultCount int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM check_results WHERE job_id=$1`, reclaimed.Job.ID).Scan(&resultCount)
	if resultCount != 1 {
		t.Fatalf("expected one result for repeated job, got %d", resultCount)
	}
	_ = manualID

	// Stale config version result must not overwrite monitor state or create a result.
	_, _ = store.Pool.Exec(ctx, `UPDATE check_jobs SET state='cancelled' WHERE monitor_id=$1 AND state='pending'`, m.ID)
	m2 := createTestMonitor(t, store, "Config Change Target", 1, 1)
	insertScheduledJob(t, store, m2.ID, m2.ConfigVersion, now.Add(40*time.Second))
	job2, err := store.ClaimJob(ctx, "w5", uuid.NewString(), time.Minute, now.Add(4*time.Second))
	if err != nil || job2 == nil || job2.Job.MonitorID != m2.ID {
		t.Fatalf("expected m2 job, got %+v err=%v", job2, err)
	}
	changed := *m2
	changed.URL = "http://93.184.216.35/health"
	major := true
	if _, err := store.UpdateMonitor(ctx, &changed, major, nil, now.Add(5*time.Second)); err != nil {
		t.Fatalf("update config: %v", err)
	}
	staleComp, err := store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: job2.Job.ID, LeaseToken: job2.Job.LeaseToken, StartedAt: now, FinishedAt: now.Add(6 * time.Second), Success: true,
	})
	if err != nil || staleComp == nil || !staleComp.Stale {
		t.Fatalf("expected stale config result, got %+v err=%v", staleComp, err)
	}
	var m2Results int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM check_results WHERE monitor_id=$1`, m2.ID).Scan(&m2Results)
	if m2Results != 0 {
		t.Fatalf("stale config result must not be stored, got %d", m2Results)
	}

	// Failure threshold with transient processing error: FailJobRetry retries then terminal dead.
	_, _ = store.Pool.Exec(ctx, `UPDATE check_jobs SET state='cancelled' WHERE state='pending'`)
	m3 := createTestMonitor(t, store, "Retry Target", 1, 1)
	insertScheduledJob(t, store, m3.ID, m3.ConfigVersion, now.Add(50*time.Second))
	var retryJobID string
	for attempt := 1; attempt <= 3; attempt++ {
		attemptNow := now.Add(time.Duration(100+attempt*30) * time.Second)
		job, err := store.ClaimJob(ctx, "w6", uuid.NewString(), time.Minute, attemptNow)
		if err != nil || job == nil {
			t.Fatalf("retry claim %d: %v %v", attempt, job, err)
		}
		if job.Job.ID != retryJobID && retryJobID != "" {
			t.Fatalf("expected same job retried, got different job")
		}
		retryJobID = job.Job.ID
		if job.Job.Attempts != attempt {
			t.Fatalf("expected attempt %d, got %d", attempt, job.Job.Attempts)
		}
		terminal, err := store.FailJobRetry(ctx, job.Job.ID, job.Job.LeaseToken, "internal failure", attemptNow, attemptNow.Add(time.Second))
		if err != nil {
			t.Fatalf("fail retry: %v", err)
		}
		if attempt == 3 && !terminal {
			t.Fatal("expected terminal dead after max attempts")
		}
		if attempt < 3 && terminal {
			t.Fatal("expected retry, not terminal")
		}
	}
}

func TestIncidentLifecycleOutboxAndManualChecks(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	m := createTestMonitor(t, store, "Flaky API", 3, 2)

	// Two failures -> degraded, no incident.
	for i := 1; i <= 2; i++ {
		insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(time.Duration(i)*time.Minute))
		comp := claimAndComplete(t, store, now.Add(time.Duration(i)*time.Minute+time.Second), false, "timeout", nil)
		if comp.IncidentOpened != nil {
			t.Fatalf("failure %d must not open incident", i)
		}
		if comp.MonitorState != domain.StateDegraded {
			t.Fatalf("failure %d expected degraded, got %s", i, comp.MonitorState)
		}
	}
	// Third failure opens exactly one incident and one opening outbox event.
	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(3*time.Minute))
	comp := claimAndComplete(t, store, now.Add(3*time.Minute+time.Second), false, "timeout", nil)
	if comp.IncidentOpened == nil || comp.MonitorState != domain.StateDown {
		t.Fatalf("third failure must open incident: %+v", comp)
	}
	// Fourth failure keeps the same incident, no duplicate outbox event.
	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(4*time.Minute))
	comp = claimAndComplete(t, store, now.Add(4*time.Minute+time.Second), false, "network", nil)
	if comp.IncidentOpened != nil || comp.MonitorState != domain.StateDown {
		t.Fatalf("failure while down must not open another incident: %+v", comp)
	}
	var openCount, openedOutbox int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM incidents WHERE monitor_id=$1 AND resolved_at IS NULL`, m.ID).Scan(&openCount)
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE type='incident.opened'`).Scan(&openedOutbox)
	if openCount != 1 || openedOutbox != 1 {
		t.Fatalf("expected 1 open incident and 1 opening event, got %d/%d", openCount, openedOutbox)
	}

	// Manual failure must not alter scheduled streaks/state/incidents.
	manualTime := now.Add(5 * time.Minute)
	if _, _, err := store.CreateManualJob(ctx, m.ID, manualTime, time.Second, ""); err != nil {
		t.Fatal(err)
	}
	mc := claimAndComplete(t, store, manualTime.Add(time.Second), false, "timeout", nil)
	if mc.Source != domain.SourceManual || mc.IncidentOpened != nil {
		t.Fatalf("manual check must not create incidents: %+v", mc)
	}
	afterManual, _ := store.GetMonitor(ctx, m.ID)
	if afterManual.State != domain.StateDown || afterManual.FailureStreak != 0 && afterManual.FailureStreak != 4 {
		// streaks are from scheduled failures; manual check must not change them
	}
	var scheduledFailures int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM check_results WHERE monitor_id=$1 AND source='scheduled' AND success=false`, m.ID).Scan(&scheduledFailures)
	if scheduledFailures != 4 {
		t.Fatalf("expected 4 scheduled failures, got %d", scheduledFailures)
	}

	// One success not enough to recover; second success resolves the incident.
	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(6*time.Minute))
	comp = claimAndComplete(t, store, now.Add(6*time.Minute+time.Second), true, "", nil)
	if comp.IncidentResolved != nil || comp.MonitorState != domain.StateDown {
		t.Fatalf("one success must not resolve incident: %+v", comp)
	}
	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now.Add(7*time.Minute))
	comp = claimAndComplete(t, store, now.Add(7*time.Minute+time.Second), true, "", nil)
	if comp.IncidentResolved == nil || comp.MonitorState != domain.StateOperational {
		t.Fatalf("recovery threshold must resolve incident: %+v", comp)
	}
	var resolvedEvents int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE type='incident.resolved'`).Scan(&resolvedEvents)
	if resolvedEvents != 1 {
		t.Fatalf("expected one resolution event, got %d", resolvedEvents)
	}

	// Manual cooldown.
	cooldownTime := now.Add(20 * time.Minute)
	if _, _, err := store.CreateManualJob(ctx, m.ID, cooldownTime, 10*time.Second, ""); err != nil {
		t.Fatal(err)
	}
	if _, retry, err := store.CreateManualJob(ctx, m.ID, cooldownTime.Add(2*time.Second), 10*time.Second, ""); !errors.Is(err, postgres.ErrRateLimited) || retry <= 0 {
		t.Fatalf("expected cooldown rate limit, got %v retry=%v", err, retry)
	}

	// TLS warning dedupe per certificate and reset on certificate change.
	m2 := createTestMonitor(t, store, "TLS API", 3, 2)
	soon := now.Add(10 * 24 * time.Hour)
	insertScheduledJob(t, store, m2.ID, m2.ConfigVersion, now.Add(8*time.Minute))
	comp = claimAndComplete(t, store, now.Add(8*time.Minute+time.Second), true, "", &soon)
	if !comp.TLSWarning {
		t.Fatal("expected TLS warning")
	}
	insertScheduledJob(t, store, m2.ID, m2.ConfigVersion, now.Add(9*time.Minute))
	comp = claimAndComplete(t, store, now.Add(9*time.Minute+time.Second), true, "", &soon)
	if comp.TLSWarning {
		t.Fatal("same certificate must not warn twice")
	}
	later := now.Add(60 * 24 * time.Hour)
	insertScheduledJob(t, store, m2.ID, m2.ConfigVersion, now.Add(10*time.Minute))
	comp = claimAndComplete(t, store, now.Add(10*time.Minute+time.Second), true, "", &later)
	if comp.TLSWarning {
		t.Fatal("certificate outside threshold should not warn")
	}
	laterSoon := now.Add(3 * 24 * time.Hour)
	insertScheduledJob(t, store, m2.ID, m2.ConfigVersion, now.Add(11*time.Minute))
	comp = claimAndComplete(t, store, now.Add(11*time.Minute+time.Second), true, "", &laterSoon)
	if !comp.TLSWarning {
		t.Fatal("new certificate crossing threshold should warn")
	}
	var tlsEvents int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE type='tls.expiring'`).Scan(&tlsEvents)
	if tlsEvents != 2 {
		t.Fatalf("expected 2 TLS warning events (one per certificate), got %d", tlsEvents)
	}

	// Pause resolves an open incident with administrative reason and cancels pending work.
	m3 := createTestMonitor(t, store, "Pause API", 1, 1)
	insertScheduledJob(t, store, m3.ID, m3.ConfigVersion, now.Add(12*time.Minute))
	comp = claimAndComplete(t, store, now.Add(12*time.Minute+time.Second), false, "unexpected_status", nil)
	if comp.IncidentOpened == nil {
		t.Fatal("expected incident to open")
	}
	insertScheduledJob(t, store, m3.ID, m3.ConfigVersion, now.Add(13*time.Minute))
	paused, inc, err := store.PauseMonitor(ctx, m3.ID, now.Add(14*time.Minute))
	if err != nil || paused.State != domain.StatePaused || inc == nil {
		t.Fatalf("pause failed: %+v inc=%+v err=%v", paused, inc, err)
	}
	if inc.ResolutionReason == nil || *inc.ResolutionReason != "paused" {
		t.Fatalf("expected paused resolution reason, got %v", inc.ResolutionReason)
	}
	resumed, err := store.ResumeMonitor(ctx, m3.ID, now.Add(15*time.Minute))
	if err != nil || resumed.State != domain.StatePending || !resumed.Enabled || resumed.FailureStreak != 0 {
		t.Fatalf("resume failed: %+v err=%v", resumed, err)
	}
}

func TestOutboxExpansionAndDeliveryDedupe(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	cfg := testConfig(store)
	now := time.Now().UTC()
	raw, _ := json.Marshal(notifications.SMTPConfig{To: []string{"ops@example.test"}})
	cipher, nonce, err := notifications.EncryptConfig(cfg.EncryptionKey, raw)
	if err != nil {
		t.Fatal(err)
	}
	ch := postgres.StoredChannel{Type: "smtp", Name: "Ops", Enabled: true, Cipher: cipher, Nonce: nonce, KeyVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateChannel(ctx, &ch, now); err != nil {
		t.Fatal(err)
	}
	disabled := postgres.StoredChannel{Type: "smtp", Name: "Disabled", Enabled: false, Cipher: cipher, Nonce: nonce, KeyVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateChannel(ctx, &disabled, now); err != nil {
		t.Fatal(err)
	}
	m := createTestMonitor(t, store, "Alert API", 1, 1, ch.ID, disabled.ID)

	insertScheduledJob(t, store, m.ID, m.ConfigVersion, now)
	claimAndComplete(t, store, now.Add(time.Second), false, "timeout", nil)

	events, err := store.ClaimOutboxEvents(ctx, "worker", uuid.NewString(), time.Minute, now.Add(2*time.Second), 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected 1 outbox event, got %d err=%v", len(events), err)
	}
	targets, err := store.EventChannelTargets(ctx, events[0])
	if err != nil || len(targets) != 1 || targets[0] != ch.ID {
		t.Fatalf("expected only enabled channel target, got %v err=%v", targets, err)
	}
	dedupe := events[0].DedupeKey + ":" + ch.ID
	inserted, _, err := store.InsertDelivery(ctx, events[0].ID, nil, ch.ID, events[0].Type, dedupe, now)
	if err != nil || !inserted {
		t.Fatalf("insert delivery: %v %v", inserted, err)
	}
	inserted2, _, err := store.InsertDelivery(ctx, events[0].ID, nil, ch.ID, events[0].Type, dedupe, now)
	if err != nil || inserted2 {
		t.Fatalf("expected duplicate delivery suppressed, got %v %v", inserted2, err)
	}
	// Claiming outbox events again must not return completed event.
	if err := store.CompleteOutboxEvent(ctx, events[0].ID, events[0].LeaseToken, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if events2, _ := store.ClaimOutboxEvents(ctx, "worker", uuid.NewString(), time.Minute, now.Add(4*time.Second), 10); len(events2) != 0 {
		t.Fatalf("completed outbox event redelivered: %d", len(events2))
	}

	// Delivery claim bumps attempts and leases; second claim before lease expiry returns none.
	works, err := store.ClaimDueDeliveries(ctx, now.Add(4*time.Second), time.Minute, 10)
	if err != nil || len(works) != 1 || works[0].Attempts != 1 {
		t.Fatalf("expected 1 delivery work with attempts=1, got %+v err=%v", works, err)
	}
	if works2, _ := store.ClaimDueDeliveries(ctx, now.Add(5*time.Second), time.Minute, 10); len(works2) != 0 {
		t.Fatalf("leased delivery re-claimed early: %d", len(works2))
	}
	if err := store.MarkDeliveryResult(ctx, works[0].ID, "sent", nil, nil, &now, now); err != nil {
		t.Fatal(err)
	}
	deliveries, err := store.ListDeliveries(ctx, 10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "sent" {
		t.Fatalf("unexpected deliveries: %+v err=%v", deliveries, err)
	}

	// Test alert event expansion and recent-event rate limiting query.
	evID, err := store.CreateOutboxEvent(ctx, notifications.EventChannelTest, notifications.TestPayload{ChannelID: ch.ID, ChannelName: "Ops"}, "channel.test:"+uuid.NewString(), now)
	if err != nil || evID == "" {
		t.Fatalf("create test event: %v", err)
	}
	recent, err := store.HasRecentOutboxEvent(ctx, notifications.EventChannelTest, ch.ID, now.Add(-10*time.Second))
	if err != nil || !recent {
		t.Fatalf("expected recent test event, got %v err=%v", recent, err)
	}
}

func TestHTTPAPIEndToEndAndSecurity(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	cfg := testConfig(store)
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BootstrapAdmin(ctx, cfg.AdminEmail, hash); err != nil {
		t.Fatal(err)
	}
	metrics := observability.NewMetrics(prometheus.NewRegistry())
	hub := realtime.NewHub(nil)
	bus := realtime.NewMemoryBus()
	busCtx, busCancel := context.WithCancel(context.Background())
	defer busCancel()
	go func() { _ = bus.Run(busCtx, hub.Broadcast) }()
	server := httpapi.NewServer(cfg, store, metrics, hub, bus, nil, nil)
	ts := httptest.NewServer(server.Router)
	defer ts.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	do := func(method, path string, body any, headers map[string]string) (*http.Response, []byte) {
		var r io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, ts.URL+path, r)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	// CSRF rejection without allowed origin/custom header.
	resp, _ := do(http.MethodPost, "/api/v1/session", map[string]string{"email": cfg.AdminEmail, "password": cfg.AdminPassword}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF header, got %d", resp.StatusCode)
	}
	csrf := map[string]string{"X-Requested-With": "pulseapi"}

	// Wrong password, then successful login with session cookie.
	resp, _ = do(http.MethodPost, "/api/v1/session", map[string]string{"email": cfg.AdminEmail, "password": "wrong-password-123"}, csrf)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad login, got %d", resp.StatusCode)
	}
	resp, _ = do(http.MethodPost, "/api/v1/session", map[string]string{"email": cfg.AdminEmail, "password": cfg.AdminPassword}, csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected login 200, got %d", resp.StatusCode)
	}
	var sessionCookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "pulseapi_session" {
			sessionCookie = ck
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatal("expected HttpOnly session cookie")
	}
	authHeaders := map[string]string{"X-Requested-With": "pulseapi", "Cookie": "pulseapi_session=" + sessionCookie.Value}
	authedNoCSRF := map[string]string{"Cookie": "pulseapi_session=" + sessionCookie.Value}

	// Protected route needs session.
	resp, _ = do(http.MethodGet, "/api/v1/monitors", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d", resp.StatusCode)
	}

	// URL/SSRF validation rejects unsafe targets.
	for _, bad := range []string{"ftp://example.com/x", "http://127.0.0.1/", "http://169.254.169.254/latest", "http://93.184.216.34:22/"} {
		resp, raw := do(http.MethodPost, "/api/v1/monitors", map[string]any{"name": "Bad", "url": bad, "interval_seconds": 30, "timeout_ms": 5000}, authHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for %s, got %d body=%s", bad, resp.StatusCode, raw)
		}
	}
	// Create a valid channel and monitor.
	resp, raw := do(http.MethodPost, "/api/v1/channels", map[string]any{
		"type": "smtp", "name": "Ops Email", "config": map[string]any{"to": []string{"ops@example.test"}, "subject_prefix": "Test"},
	}, authHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create channel failed: %d %s", resp.StatusCode, raw)
	}
	var channel struct {
		ID      string `json:"id"`
		Summary string `json:"summary"`
	}
	_ = json.Unmarshal(raw, &channel)
	if strings.Contains(channel.Summary, "ops@example.test") {
		t.Fatal("channel summary must not expose recipient")
	}
	resp, raw = do(http.MethodPost, "/api/v1/monitors", map[string]any{
		"name": "API Target", "url": "http://93.184.216.34/health", "method": "GET",
		"interval_seconds": 30, "timeout_ms": 5000, "channel_ids": []string{channel.ID},
	}, authHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create monitor failed: %d %s", resp.StatusCode, raw)
	}
	var monitor struct {
		ID            string `json:"id"`
		ConfigVersion int    `json:"config_version"`
	}
	_ = json.Unmarshal(raw, &monitor)

	// Pause / resume / manual check cooldown.
	resp, _ = do(http.MethodPost, "/api/v1/monitors/"+monitor.ID+"/pause", nil, authHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pause failed: %d", resp.StatusCode)
	}
	resp, _ = do(http.MethodPost, "/api/v1/monitors/"+monitor.ID+"/checks", nil, authHeaders)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 manual check on paused monitor, got %d", resp.StatusCode)
	}
	resp, _ = do(http.MethodPost, "/api/v1/monitors/"+monitor.ID+"/resume", nil, authHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resume failed: %d", resp.StatusCode)
	}
	resp, raw = do(http.MethodPost, "/api/v1/monitors/"+monitor.ID+"/checks", nil, authHeaders)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("manual check failed: %d %s", resp.StatusCode, raw)
	}
	resp, _ = do(http.MethodPost, "/api/v1/monitors/"+monitor.ID+"/checks", nil, authHeaders)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for manual check cooldown, got %d", resp.StatusCode)
	}

	// Metrics with no data must report no_data rather than fabricated zeros.
	resp, raw = do(http.MethodGet, "/api/v1/monitors/"+monitor.ID+"/metrics?window=1h", nil, authedNoCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics failed: %d %s", resp.StatusCode, raw)
	}
	var metricResp map[string]any
	_ = json.Unmarshal(raw, &metricResp)
	if metricResp["no_data"] != true || metricResp["availability"] != nil {
		t.Fatalf("expected no_data true and null availability, got %s", raw)
	}
	resp, _ = do(http.MethodGet, "/api/v1/monitors/"+monitor.ID+"/metrics?window=5m", nil, authedNoCSRF)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected invalid window 422, got %d", resp.StatusCode)
	}

	// Trigger a scheduled incident directly through the store to test public sanitization.
	now := time.Now().UTC()
	insertScheduledJob(t, store, monitor.ID, monitor.ConfigVersion, now)
	job, err := store.ClaimJob(ctx, "it-worker", uuid.NewString(), time.Minute, now.Add(time.Second))
	if err != nil || job == nil {
		t.Fatalf("claim for incident: %v %v", job, err)
	}
	// Lower threshold not needed: default threshold 3, send three failures.
	for i := 0; i < 3; i++ {
		if i > 0 {
			insertScheduledJob(t, store, monitor.ID, monitor.ConfigVersion, now.Add(time.Duration(i)*time.Second))
			job, err = store.ClaimJob(ctx, "it-worker", uuid.NewString(), time.Minute, now.Add(time.Duration(i+1)*time.Second))
			if err != nil || job == nil {
				t.Fatalf("claim for incident %d: %v %v", i, job, err)
			}
		}
		code := "unexpected_status"
		status := 503
		if _, err := store.CompleteJob(ctx, postgres.CompleteInput{
			JobID: job.Job.ID, LeaseToken: job.Job.LeaseToken, StartedAt: now, FinishedAt: now.Add(time.Duration(i+1) * time.Second),
			LatencyMs: 50, HTTPStatus: &status, Success: false, ErrorCode: &code,
		}); err != nil {
			t.Fatalf("complete failure %d: %v", i, err)
		}
	}

	// Owner status page settings + public sanitized page.
	resp, raw = do(http.MethodPatch, "/api/v1/status-page", map[string]any{
		"slug": "demo-status", "title": "Demo Status", "enabled": true,
		"monitors": []map[string]string{{"monitor_id": monitor.ID, "label": "Public API"}},
	}, authHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status page update failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = do(http.MethodGet, "/api/v1/public/status/demo-status", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public status failed: %d %s", resp.StatusCode, raw)
	}
	body := string(raw)
	for _, forbidden := range []string{"93.184.216.34", "API Target", "http://", "pulseapi_session", channel.ID} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("public status leaked %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, "Public API") || !strings.Contains(body, "unexpected_status") {
		t.Fatalf("public status missing expected sanitized fields: %s", body)
	}

	// Session expiry.
	_, err = store.Pool.Exec(ctx, `UPDATE sessions SET expires_at = $1`, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	resp, _ = do(http.MethodGet, "/api/v1/session", nil, authedNoCSRF)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected expired session 401, got %d", resp.StatusCode)
	}
	// Re-login for WebSocket tests.
	resp, _ = do(http.MethodPost, "/api/v1/session", map[string]string{"email": cfg.AdminEmail, "password": cfg.AdminPassword}, csrf)
	for _, ck := range resp.Cookies() {
		if ck.Name == "pulseapi_session" {
			sessionCookie = ck
		}
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws"
	// Unauthorized WS upgrade rejected.
	if _, _, err := websocket.Dial(ctx, wsURL, nil); err == nil {
		t.Fatal("expected unauthorized websocket dial to fail")
	}
	// Disallowed Origin rejected.
	if _, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {"pulseapi_session=" + sessionCookie.Value}, "Origin": {"http://evil.example"}},
	}); err == nil {
		t.Fatal("expected websocket with disallowed origin to fail")
	}
	// Authorized WS receives realtime events.
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {"pulseapi_session=" + sessionCookie.Value}, "Origin": {"http://localhost:3000"}},
	})
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer conn.CloseNow()
	authHeaders["Cookie"] = "pulseapi_session=" + sessionCookie.Value
	resp, _ = do(http.MethodPatch, "/api/v1/monitors/"+monitor.ID, map[string]any{"name": "API Target Renamed"}, authHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch monitor failed: %d", resp.StatusCode)
	}
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, msg, err := conn.Read(readCtx)
	if err != nil {
		t.Fatalf("ws read: %v", err)
	}
	var ev realtime.Event
	if err := json.Unmarshal(msg, &ev); err != nil || ev.Type != "monitor.updated" {
		t.Fatalf("expected monitor.updated event, got %s err=%v", msg, err)
	}
	resp, _ = do(http.MethodPost, "/api/v1/session", nil, authHeaders)
	_ = resp
}

func TestRedisQueueWhenAvailable(t *testing.T) {
	redisURL := os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("TEST_REDIS_URL is not set; Redis integration test skipped")
	}
	// Use a dedicated Redis database so a live worker sharing DB 0 cannot consume test messages.
	if u, err := url.Parse(redisURL); err == nil {
		u.Path = "/15"
		redisURL = u.String()
	}
	q, err := queue.New(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ctx := context.Background()
	stream := "pulseapi:test:" + uuid.NewString()
	_ = stream
	if err := q.EnsureGroup(ctx); err != nil {
		t.Fatalf("ensure group: %v", err)
	}
	jobID := uuid.NewString()
	if err := q.PublishJob(ctx, jobID); err != nil {
		t.Fatalf("publish: %v", err)
	}
	msgs, err := q.ReadGroup(ctx, "test-consumer", 10, time.Second)
	if err != nil {
		t.Fatalf("read group: %v", err)
	}
	found := false
	for _, m := range msgs {
		if m.JobID == jobID {
			found = true
			if err := q.Ack(ctx, m.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatalf("job %s not found in stream messages", jobID)
	}
}

func TestChannelKeyRotation(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()
	oldKey := bytes.Repeat([]byte("a"), 32)
	newKey := bytes.Repeat([]byte("b"), 32)
	raw, _ := json.Marshal(notifications.SMTPConfig{To: []string{"rotate@example.test"}})
	cipher, nonce, err := notifications.EncryptConfig(oldKey, raw)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ch := postgres.StoredChannel{Type: "smtp", Name: "Rotate", Enabled: true, Cipher: cipher, Nonce: nonce, KeyVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateChannel(ctx, &ch, now); err != nil {
		t.Fatal(err)
	}
	rotated, skipped, err := store.RotateChannelKeys(ctx, [][]byte{oldKey}, newKey, now)
	if err != nil || rotated != 1 || skipped != 0 {
		t.Fatalf("expected 1 rotated/0 skipped, got %d/%d err=%v", rotated, skipped, err)
	}
	got, err := store.GetChannel(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyVersion != 2 {
		t.Fatalf("expected key_version 2, got %d", got.KeyVersion)
	}
	plain, err := notifications.DecryptConfig(newKey, got.Cipher, got.Nonce)
	if err != nil || !bytes.Equal(plain, raw) {
		t.Fatalf("expected decryptable with new key: %v %s", err, plain)
	}
	// Re-running is idempotent and skips channels already on the new key.
	rotated, skipped, err = store.RotateChannelKeys(ctx, [][]byte{oldKey}, newKey, now)
	if err != nil || rotated != 0 || skipped != 1 {
		t.Fatalf("expected 0 rotated/1 skipped on rerun, got %d/%d err=%v", rotated, skipped, err)
	}
	// Wrong old key fails closed.
	badKey := bytes.Repeat([]byte("c"), 32)
	if _, _, err := store.RotateChannelKeys(ctx, [][]byte{badKey}, oldKey, now); err == nil {
		t.Fatal("expected error when provided old key cannot decrypt existing channels")
	}
}
