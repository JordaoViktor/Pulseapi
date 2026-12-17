package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/incidents"
	"github.com/JordaoViktor/pulseapi/backend/internal/metrics"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/scheduler"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrRateLimited   = errors.New("rate limited")
	ErrMonitorPaused = errors.New("monitor is paused")
	ErrNotClaimable  = errors.New("job not claimable")
)

const jobColumns = `id::text, monitor_id::text, scheduled_at, source, config_version, state, attempts,
	max_attempts, coalesce(lease_owner,''), coalesce(lease_token::text,''), lease_expires_at,
	next_attempt_at, dispatched_at, last_error, trace_parent, created_at`

func scanJob(row interface{ Scan(...any) error }) (*domain.CheckJob, error) {
	var j domain.CheckJob
	err := row.Scan(&j.ID, &j.MonitorID, &j.ScheduledAt, &j.Source, &j.ConfigVersion, &j.State, &j.Attempts,
		&j.MaxAttempts, &j.LeaseOwner, &j.LeaseToken, &j.LeaseExpires, &j.NextAttemptAt, &j.DispatchedAt,
		&j.LastError, &j.TraceParent, &j.CreatedAt)
	if err != nil {
		return nil, mapError(err)
	}
	return &j, nil
}

type ClaimedJob struct {
	JobID         string
	MonitorID     string
	ScheduledAt   time.Time
	Source        string
	ConfigVersion int
	Lag           time.Duration
}

// ClaimDueMonitors atomically claims due monitors and creates durable scheduled jobs.
func (s *Store) ClaimDueMonitors(ctx context.Context, now time.Time, batch int) ([]ClaimedJob, error) {
	if batch <= 0 {
		batch = 100
	}
	now = now.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `SELECT `+monitorColumns+` FROM monitors
		WHERE enabled AND next_check_at <= $1
		ORDER BY next_check_at ASC, id ASC
		LIMIT $2 FOR UPDATE SKIP LOCKED`, now, batch)
	if err != nil {
		return nil, err
	}
	var monitors []*domain.Monitor
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		monitors = append(monitors, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var claimed []ClaimedJob
	for _, m := range monitors {
		scheduledAt := m.NextCheckAt.UTC()
		next := scheduler.NextCheckAfterClaim(scheduledAt, now, time.Duration(m.IntervalSeconds)*time.Second)
		if _, err := tx.Exec(ctx, `UPDATE monitors SET next_check_at = $2, updated_at = $1 WHERE id = $3`, now, next, m.ID); err != nil {
			return nil, err
		}
		jobID := uuid.NewString()
		var inserted string
		err := tx.QueryRow(ctx, `INSERT INTO check_jobs (id, monitor_id, scheduled_at, source, config_version, state, next_attempt_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'scheduled', $4, 'pending', $5, $5, $5)
			ON CONFLICT DO NOTHING RETURNING id::text`,
			jobID, m.ID, scheduledAt, m.ConfigVersion, now).Scan(&inserted)
		if err != nil {
			if isNoRows(err) {
				continue
			}
			return nil, err
		}
		lag := now.Sub(scheduledAt)
		if lag < 0 {
			lag = 0
		}
		claimed = append(claimed, ClaimedJob{
			JobID: inserted, MonitorID: m.ID, ScheduledAt: scheduledAt, Source: domain.SourceScheduled,
			ConfigVersion: m.ConfigVersion, Lag: lag,
		})
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return claimed, nil
}

func (s *Store) RecoverExpiredLeases(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE check_jobs SET
			state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'pending' END,
			next_attempt_at = CASE WHEN attempts >= max_attempts THEN next_attempt_at ELSE $1 END,
			dispatched_at = NULL,
			lease_owner = NULL, lease_token = NULL, lease_expires_at = NULL,
			last_error = COALESCE(last_error, 'lease expired'),
			updated_at = $1
		WHERE state = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < $1`, now.UTC())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

type JobToRun struct {
	Job     domain.CheckJob
	Monitor domain.Monitor
}

func (s *Store) ClaimJob(ctx context.Context, workerID, leaseToken string, leaseDuration time.Duration, now time.Time) (*JobToRun, error) {
	now = now.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var jobID string
	err = tx.QueryRow(ctx, `
		SELECT j.id::text FROM check_jobs j
		WHERE j.state = 'pending' AND j.next_attempt_at <= $1
		  AND NOT EXISTS (SELECT 1 FROM check_jobs r WHERE r.monitor_id = j.monitor_id AND r.state = 'running')
		ORDER BY j.next_attempt_at ASC, j.id ASC
		LIMIT 1 FOR UPDATE SKIP LOCKED`, now).Scan(&jobID)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	job, err := claimLockedJob(ctx, tx, jobID, workerID, leaseToken, leaseDuration, now)
	if err != nil {
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotClaimable) {
			return nil, nil
		}
		return nil, err
	}
	if job == nil {
		return nil, nil
	}
	m, err := s.fetchMonitorForJob(ctx, tx, job.MonitorID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='cancelled', updated_at=$2 WHERE id=$1`, job.ID, now)
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return nil, nil
		}
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &JobToRun{Job: *job, Monitor: *m}, nil
}

func (s *Store) ClaimJobByID(ctx context.Context, jobID, workerID, leaseToken string, leaseDuration time.Duration, now time.Time) (*JobToRun, error) {
	now = now.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	row := tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM check_jobs WHERE id = $1 FOR UPDATE`, jobID)
	job, err := scanJob(row)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if job.State == "running" && job.LeaseExpires != nil && job.LeaseExpires.After(now) {
		return nil, nil
	}
	if job.State != "pending" && job.State != "running" {
		return nil, nil
	}
	if job.State == "running" && job.Attempts >= job.MaxAttempts {
		_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='dead', lease_owner=NULL, lease_token=NULL, lease_expires_at=NULL, updated_at=$2 WHERE id=$1`, job.ID, now)
		_ = tx.Commit(ctx)
		return nil, nil
	}
	if job.NextAttemptAt.After(now) && job.State == "pending" {
		return nil, nil
	}
	var runningOther bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM check_jobs WHERE monitor_id=$1 AND state='running' AND id <> $2)`, job.MonitorID, job.ID).Scan(&runningOther); err != nil {
		return nil, err
	}
	if runningOther {
		return nil, nil
	}
	res, err := tx.Exec(ctx, `UPDATE check_jobs SET state='running', attempts=attempts+1, lease_owner=$2, lease_token=$3,
		lease_expires_at=$4, updated_at=$5 WHERE id=$1 AND state IN ('pending','running')`,
		job.ID, workerID, leaseToken, now.Add(leaseDuration), now)
	if err != nil {
		if mapError(err) == ErrConflict {
			return nil, nil
		}
		return nil, err
	}
	if res.RowsAffected() == 0 {
		return nil, nil
	}
	job.State = "running"
	job.Attempts++
	job.LeaseOwner = workerID
	job.LeaseToken = leaseToken
	exp := now.Add(leaseDuration)
	job.LeaseExpires = &exp
	m, err := s.fetchMonitorForJob(ctx, tx, job.MonitorID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='cancelled', updated_at=$2 WHERE id=$1`, job.ID, now)
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return nil, nil
		}
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &JobToRun{Job: *job, Monitor: *m}, nil
}

func claimLockedJob(ctx context.Context, tx pgx.Tx, jobID, workerID, leaseToken string, leaseDuration time.Duration, now time.Time) (*domain.CheckJob, error) {
	row := tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM check_jobs WHERE id = $1 FOR UPDATE`, jobID)
	job, err := scanJob(row)
	if err != nil {
		return nil, err
	}
	if job.State != "pending" {
		return nil, ErrNotClaimable
	}
	res, err := tx.Exec(ctx, `UPDATE check_jobs SET state='running', attempts=attempts+1, lease_owner=$2, lease_token=$3,
		lease_expires_at=$4, updated_at=$5 WHERE id=$1`, job.ID, workerID, leaseToken, now.Add(leaseDuration), now)
	if err != nil {
		return nil, mapError(err)
	}
	if res.RowsAffected() == 0 {
		return nil, ErrNotClaimable
	}
	job.State = "running"
	job.Attempts++
	job.LeaseOwner = workerID
	job.LeaseToken = leaseToken
	exp := now.Add(leaseDuration)
	job.LeaseExpires = &exp
	return job, nil
}

func (s *Store) fetchMonitorForJob(ctx context.Context, q Querier, monitorID string) (*domain.Monitor, error) {
	return scanMonitor(q.QueryRow(ctx, `SELECT `+monitorColumns+` FROM monitors WHERE id = $1`, monitorID))
}

type CompleteInput struct {
	JobID       string
	LeaseToken  string
	StartedAt   time.Time
	FinishedAt  time.Time
	LatencyMs   int
	HTTPStatus  *int
	Success     bool
	ErrorCode   *string
	TLSNotAfter *time.Time
	DNSms       *int
	ConnectMs   *int
	TLSMs       *int
	TTFBMs      *int
}

type Completion struct {
	JobID            string
	MonitorID        string
	MonitorName      string
	Source           string
	Result           domain.CheckResult
	MonitorState     string
	IncidentOpened   *domain.Incident
	IncidentResolved *domain.Incident
	TLSWarning       bool
	Duplicate        bool
	Stale            bool
}

// CompleteJob persists a probe result, updates monitor/incident state and inserts outbox events
// in one transaction guarded by the current job lease and config version.
func (s *Store) CompleteJob(ctx context.Context, in CompleteInput) (*Completion, error) {
	now := in.FinishedAt.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	job, err := scanJob(tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM check_jobs WHERE id = $1 FOR UPDATE`, in.JobID))
	if err != nil {
		return nil, err
	}
	if job.State == "succeeded" {
		return &Completion{JobID: job.ID, MonitorID: job.MonitorID, Duplicate: true}, nil
	}
	if job.State != "running" || job.LeaseToken != in.LeaseToken {
		return &Completion{JobID: job.ID, MonitorID: job.MonitorID, Stale: true}, nil
	}
	monitor, err := fetchMonitorForUpdate(ctx, tx, job.MonitorID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='cancelled', updated_at=$2 WHERE id=$1`, job.ID, now)
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return &Completion{JobID: job.ID, MonitorID: job.MonitorID, Stale: true}, nil
		}
		return nil, err
	}
	if job.ConfigVersion != monitor.ConfigVersion || !monitor.Enabled || monitor.State == domain.StatePaused {
		_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='stale', lease_owner=NULL, lease_token=NULL, lease_expires_at=NULL, updated_at=$2 WHERE id=$1`, job.ID, now)
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return &Completion{JobID: job.ID, MonitorID: job.MonitorID, MonitorName: monitor.Name, MonitorState: monitor.State, Stale: true}, nil
	}

	result := domain.CheckResult{
		ID: uuid.NewString(), JobID: job.ID, MonitorID: job.MonitorID, Source: job.Source,
		ScheduledAt: job.ScheduledAt.UTC(), StartedAt: in.StartedAt.UTC(), FinishedAt: now,
		LatencyMs: in.LatencyMs, HTTPStatus: in.HTTPStatus, Success: in.Success, ErrorCode: in.ErrorCode,
		TLSNotAfter: in.TLSNotAfter, DNSms: in.DNSms, ConnectMs: in.ConnectMs, TLSMs: in.TLSMs, TTFBMs: in.TTFBMs,
	}
	var returnedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO check_results (id, job_id, monitor_id, source, scheduled_at, started_at, finished_at,
			latency_ms, http_status, success, error_code, tls_not_after, dns_ms, connect_ms, tls_ms, ttfb_ms, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$6)
		ON CONFLICT (job_id) DO NOTHING RETURNING id::text`,
		result.ID, job.ID, job.MonitorID, job.Source, result.ScheduledAt, result.StartedAt, now,
		result.LatencyMs, in.HTTPStatus, in.Success, in.ErrorCode, in.TLSNotAfter, in.DNSms, in.ConnectMs, in.TLSMs, in.TTFBMs).Scan(&returnedID)
	if err != nil {
		if isNoRows(err) {
			_, _ = tx.Exec(ctx, `UPDATE check_jobs SET state='succeeded', lease_owner=NULL, lease_token=NULL, lease_expires_at=NULL, updated_at=$2 WHERE id=$1`, job.ID, now)
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return &Completion{JobID: job.ID, MonitorID: job.MonitorID, MonitorName: monitor.Name, Duplicate: true}, nil
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE check_jobs SET state='succeeded', lease_owner=NULL, lease_token=NULL, lease_expires_at=NULL, last_error=NULL, updated_at=$2 WHERE id=$1`, job.ID, now); err != nil {
		return nil, err
	}

	comp := &Completion{
		JobID: job.ID, MonitorID: monitor.ID, MonitorName: monitor.Name, Source: job.Source,
		Result: result, MonitorState: monitor.State,
	}

	var openInc *domain.Incident
	inc, err := scanIncident(tx.QueryRow(ctx, `
		SELECT id::text, monitor_id::text, opened_at, resolved_at, opening_reason, resolution_reason, last_failure_at
		FROM incidents WHERE monitor_id = $1 AND resolved_at IS NULL FOR UPDATE`, monitor.ID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if inc != nil {
		inc.MonitorName = monitor.Name
		openInc = inc
	}

	if job.Source == domain.SourceScheduled {
		effective := *monitor
		if openInc != nil {
			effective.State = domain.StateDown
		}
		if in.Success {
			out := incidents.ApplyScheduledSuccess(effective, monitor.RecoveryThreshold)
			effective.State = out.State
			effective.FailureStreak = out.FailureStreak
			effective.SuccessStreak = out.SuccessStreak
			if out.ResolveIncident && openInc != nil {
				resolved, err := scanIncident(tx.QueryRow(ctx, `
					UPDATE incidents SET resolved_at = $2, resolution_reason = 'recovered'
					WHERE id = $1 RETURNING id::text, monitor_id::text, opened_at, resolved_at, opening_reason, resolution_reason, last_failure_at`,
					openInc.ID, now))
				if err != nil {
					return nil, err
				}
				resolved.MonitorName = monitor.Name
				if err := insertIncidentResolvedOutbox(ctx, tx, monitor, *resolved, "recovered"); err != nil {
					return nil, err
				}
				comp.IncidentResolved = resolved
				openInc = nil
			}
		} else {
			out := incidents.ApplyScheduledFailure(effective, monitor.FailureThreshold)
			effective.State = out.State
			effective.FailureStreak = out.FailureStreak
			effective.SuccessStreak = out.SuccessStreak
			reason := "failure"
			if in.ErrorCode != nil && *in.ErrorCode != "" {
				reason = *in.ErrorCode
			}
			if out.OpenIncident && openInc == nil {
				opened, err := scanIncident(tx.QueryRow(ctx, `
					INSERT INTO incidents (id, monitor_id, opened_at, opening_reason, last_failure_at, created_at)
					VALUES ($1, $2, $3, $4, $3, $3)
					RETURNING id::text, monitor_id::text, opened_at, resolved_at, opening_reason, resolution_reason, last_failure_at`,
					uuid.NewString(), monitor.ID, now, reason))
				if err != nil {
					return nil, err
				}
				opened.MonitorName = monitor.Name
				payload, _ := json.Marshal(notifications.IncidentPayload{
					IncidentID: opened.ID, MonitorID: monitor.ID, MonitorName: monitor.Name,
					Reason: reason, OpenedAt: opened.OpenedAt.UTC(),
				})
				if _, err := tx.Exec(ctx, `
					INSERT INTO outbox_events (id, type, payload, dedupe_key, state, available_at, created_at, updated_at)
					VALUES ($1, $2, $3, $4, 'pending', $5, $5, $5)
					ON CONFLICT (dedupe_key) DO NOTHING`,
					uuid.NewString(), notifications.EventIncidentOpened, payload, "incident.opened:"+opened.ID, now); err != nil {
					return nil, err
				}
				comp.IncidentOpened = opened
				openInc = opened
			} else if openInc != nil {
				if _, err := tx.Exec(ctx, `UPDATE incidents SET last_failure_at = GREATEST(last_failure_at, $2) WHERE id = $1`, openInc.ID, now); err != nil {
					return nil, err
				}
			}
		}
		if openInc != nil {
			effective.State = domain.StateDown
		}
		if _, err := tx.Exec(ctx, `
			UPDATE monitors SET state=$2, failure_streak=$3, success_streak=$4, last_checked_at=$5, updated_at=$5
			WHERE id=$1`, monitor.ID, effective.State, effective.FailureStreak, effective.SuccessStreak, now); err != nil {
			return nil, err
		}
		comp.MonitorState = effective.State

		if in.TLSNotAfter != nil {
			warn, warnedFor := false, monitor.TLSWarnedFor
			notAfter := in.TLSNotAfter.UTC()
			certChanged := monitor.TLSNotAfter == nil || !monitor.TLSNotAfter.Equal(notAfter)
			if certChanged {
				warnedFor = nil
			}
			daysLeft := int(notAfter.Sub(now).Hours() / 24)
			within := notAfter.Sub(now) <= time.Duration(monitor.TLSWarnDays)*24*time.Hour
			if within {
				if warnedFor == nil || !warnedFor.Equal(notAfter) {
					if daysLeft < 0 {
						daysLeft = 0
					}
					payload, _ := json.Marshal(notifications.TLSPayload{
						MonitorID: monitor.ID, MonitorName: monitor.Name, TLSNotAfter: notAfter, DaysLeft: daysLeft,
					})
					dedupe := fmt.Sprintf("tls.expiring:%s:%s:%d", monitor.ID, notAfter.Format(time.RFC3339), monitor.TLSWarnDays)
					if _, err := tx.Exec(ctx, `
						INSERT INTO outbox_events (id, type, payload, dedupe_key, state, available_at, created_at, updated_at)
						VALUES ($1, $2, $3, $4, 'pending', $5, $5, $5) ON CONFLICT (dedupe_key) DO NOTHING`,
						uuid.NewString(), notifications.EventTLSExpiring, payload, dedupe, now); err != nil {
						return nil, err
					}
					cert := notAfter
					warnedFor = &cert
					warn = true
				}
			} else if certChanged {
				warnedFor = nil
			}
			if _, err := tx.Exec(ctx, `UPDATE monitors SET tls_not_after=$2, tls_warned_for=$3, updated_at=$4 WHERE id=$1`,
				monitor.ID, notAfter, warnedFor, now); err != nil {
				return nil, err
			}
			comp.TLSWarning = warn
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return comp, nil
}

func fetchMonitorForUpdate(ctx context.Context, q Querier, id string) (*domain.Monitor, error) {
	return scanMonitor(q.QueryRow(ctx, `SELECT `+monitorColumns+` FROM monitors WHERE id = $1 FOR UPDATE`, id))
}

func scanIncident(row interface{ Scan(...any) error }) (*domain.Incident, error) {
	var i domain.Incident
	err := row.Scan(&i.ID, &i.MonitorID, &i.OpenedAt, &i.ResolvedAt, &i.OpeningReason, &i.ResolutionReason, &i.LastFailureAt)
	if err != nil {
		return nil, mapError(err)
	}
	i.OpenedAt = i.OpenedAt.UTC()
	i.LastFailureAt = i.LastFailureAt.UTC()
	if i.ResolvedAt != nil {
		t := i.ResolvedAt.UTC()
		i.ResolvedAt = &t
	}
	return &i, nil
}

// FailJobRetry records an infrastructure/transient processing failure for a claimed job.
func (s *Store) FailJobRetry(ctx context.Context, jobID, leaseToken, errMsg string, now, retryAt time.Time) (terminal bool, err error) {
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	var state string
	err = s.Pool.QueryRow(ctx, `
		UPDATE check_jobs SET
			state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'pending' END,
			next_attempt_at = CASE WHEN attempts >= max_attempts THEN next_attempt_at ELSE $4 END,
			dispatched_at = NULL,
			lease_owner = NULL, lease_token = NULL, lease_expires_at = NULL,
			last_error = $3, updated_at = $5
		WHERE id = $1 AND state = 'running' AND lease_token = $2
		RETURNING state`, jobID, leaseToken, errMsg, retryAt.UTC(), now.UTC()).Scan(&state)
	if err != nil {
		return false, mapError(err)
	}
	return state == "dead", nil
}

func (s *Store) CreateManualJob(ctx context.Context, monitorID string, now time.Time, cooldown time.Duration, traceParent string) (string, time.Duration, error) {
	now = now.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(ctx)
	var enabled bool
	var state string
	var version int
	err = tx.QueryRow(ctx, `SELECT enabled, state, config_version FROM monitors WHERE id = $1 FOR SHARE`, monitorID).Scan(&enabled, &state, &version)
	if err != nil {
		return "", 0, mapError(err)
	}
	if !enabled || state == domain.StatePaused {
		return "", 0, ErrMonitorPaused
	}
	var last *time.Time
	err = tx.QueryRow(ctx, `SELECT created_at FROM check_jobs WHERE monitor_id=$1 AND source='manual' ORDER BY created_at DESC LIMIT 1`, monitorID).Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", 0, err
	}
	if last != nil {
		elapsed := now.Sub(*last)
		if elapsed < cooldown {
			return "", cooldown - elapsed, ErrRateLimited
		}
	}
	id := uuid.NewString()
	var tp *string
	if traceParent != "" {
		tp = &traceParent
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO check_jobs (id, monitor_id, scheduled_at, source, config_version, state, next_attempt_at, trace_parent, created_at, updated_at)
		VALUES ($1, $2, $3, 'manual', $4, 'pending', $3, $5, $3, $3)`,
		id, monitorID, now, version, tp)
	if err != nil {
		return "", 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return id, 0, nil
}

func (s *Store) ListResults(ctx context.Context, monitorID string, limit int, cursorTime *time.Time, cursorID string) ([]domain.CheckResult, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args := []any{monitorID, limit + 1}
	query := `SELECT id::text, job_id::text, monitor_id::text, source, scheduled_at, started_at, finished_at,
		latency_ms, http_status, success, error_code, tls_not_after, dns_ms, connect_ms, tls_ms, ttfb_ms
		FROM check_results WHERE monitor_id = $1`
	if cursorTime != nil && cursorID != "" {
		query += ` AND (scheduled_at, id) < ($3, $4::uuid)`
		args = append(args, cursorTime.UTC(), cursorID)
	}
	query += ` ORDER BY scheduled_at DESC, id DESC LIMIT $2`
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []domain.CheckResult
	for rows.Next() {
		var r domain.CheckResult
		if err := rows.Scan(&r.ID, &r.JobID, &r.MonitorID, &r.Source, &r.ScheduledAt, &r.StartedAt, &r.FinishedAt,
			&r.LatencyMs, &r.HTTPStatus, &r.Success, &r.ErrorCode, &r.TLSNotAfter, &r.DNSms, &r.ConnectMs, &r.TLSMs, &r.TTFBMs); err != nil {
			return nil, false, err
		}
		r.ScheduledAt = r.ScheduledAt.UTC()
		r.StartedAt = r.StartedAt.UTC()
		r.FinishedAt = r.FinishedAt.UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

func (s *Store) GetSamples(ctx context.Context, monitorID string, from time.Time, source string) ([]metrics.Sample, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT scheduled_at, started_at, latency_ms, success, coalesce(error_code,''), source
		FROM check_results
		WHERE monitor_id = $1 AND scheduled_at >= $2 AND ($3 = '' OR source = $3)
		ORDER BY scheduled_at ASC
		LIMIT 200000`, monitorID, from.UTC(), source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metrics.Sample
	for rows.Next() {
		var sm metrics.Sample
		if err := rows.Scan(&sm.ScheduledAt, &sm.StartedAt, &sm.LatencyMs, &sm.Success, &sm.ErrorCode, &sm.Source); err != nil {
			return nil, err
		}
		out = append(out, sm)
	}
	return out, rows.Err()
}

func (s *Store) GetAllScheduledSamples(ctx context.Context, from time.Time) ([]metrics.Sample, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT scheduled_at, started_at, latency_ms, success, coalesce(error_code,''), source
		FROM check_results
		WHERE source = 'scheduled' AND scheduled_at >= $1
		ORDER BY scheduled_at ASC LIMIT 500000`, from.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metrics.Sample
	for rows.Next() {
		var sm metrics.Sample
		if err := rows.Scan(&sm.ScheduledAt, &sm.StartedAt, &sm.LatencyMs, &sm.Success, &sm.ErrorCode, &sm.Source); err != nil {
			return nil, err
		}
		out = append(out, sm)
	}
	return out, rows.Err()
}

func (s *Store) CountQueuedJobs(ctx context.Context) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM check_jobs WHERE state IN ('pending','running')`).Scan(&n)
	return n, err
}

func (s *Store) ListJobsToDispatch(ctx context.Context, now, staleBefore time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id::text FROM check_jobs
		WHERE state = 'pending' AND next_attempt_at <= $1
		  AND (dispatched_at IS NULL OR dispatched_at < $2)
		ORDER BY next_attempt_at ASC, id ASC LIMIT $3`, now.UTC(), staleBefore.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) MarkJobDispatched(ctx context.Context, jobID string, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE check_jobs SET dispatched_at = $2, updated_at = $2 WHERE id = $1 AND state = 'pending'`, jobID, now.UTC())
	return err
}

func (s *Store) CleanupRetention(ctx context.Context, now time.Time, checkDays, incidentDays int) (results, incidentsDeleted, jobs int64, err error) {
	checkCutoff := now.UTC().AddDate(0, 0, -checkDays)
	incidentCutoff := now.UTC().AddDate(0, 0, -incidentDays)

	tag, err := s.Pool.Exec(ctx, `DELETE FROM check_results WHERE created_at < $1`, checkCutoff)
	if err != nil {
		return 0, 0, 0, err
	}
	results = tag.RowsAffected()

	tag, err = s.Pool.Exec(ctx, `
		DELETE FROM check_jobs j
		WHERE j.created_at < $1 AND j.state IN ('succeeded','cancelled','stale','dead')
		  AND NOT EXISTS (SELECT 1 FROM check_results r WHERE r.job_id = j.id)`, checkCutoff)
	if err != nil {
		return results, 0, 0, err
	}
	jobs = tag.RowsAffected()

	tag, err = s.Pool.Exec(ctx, `
		DELETE FROM incidents i
		WHERE i.opened_at < $1 AND i.resolved_at IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM notification_deliveries d WHERE d.incident_id = i.id AND d.status = 'pending')
		  AND NOT EXISTS (
			SELECT 1 FROM outbox_events o
			WHERE o.state IN ('pending','processing')
			  AND o.payload->>'incident_id' = i.id::text
		  )`, incidentCutoff)
	if err != nil {
		return results, 0, jobs, err
	}
	incidentsDeleted = tag.RowsAffected()

	if _, err := s.Pool.Exec(ctx, `DELETE FROM notification_deliveries WHERE created_at < $1 AND status IN ('sent','failed','dead')`, incidentCutoff); err != nil {
		return results, incidentsDeleted, jobs, err
	}
	if _, err := s.Pool.Exec(ctx, `DELETE FROM outbox_events WHERE created_at < $1 AND state IN ('done','failed','dead')`, checkCutoff); err != nil {
		return results, incidentsDeleted, jobs, err
	}
	return results, incidentsDeleted, jobs, nil
}

type RecentResult struct {
	MonitorID   string    `json:"monitor_id"`
	MonitorName string    `json:"monitor_name"`
	Source      string    `json:"source"`
	ScheduledAt time.Time `json:"scheduled_at"`
	FinishedAt  time.Time `json:"finished_at"`
	LatencyMs   int       `json:"latency_ms"`
	HTTPStatus  *int      `json:"http_status"`
	Success     bool      `json:"success"`
	ErrorCode   *string   `json:"error_code"`
}

func (s *Store) ListRecentResults(ctx context.Context, limit int) ([]RecentResult, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT r.monitor_id::text, m.name, r.source, r.scheduled_at, r.finished_at, r.latency_ms, r.http_status, r.success, r.error_code
		FROM check_results r JOIN monitors m ON m.id = r.monitor_id
		ORDER BY r.scheduled_at DESC, r.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentResult
	for rows.Next() {
		var r RecentResult
		if err := rows.Scan(&r.MonitorID, &r.MonitorName, &r.Source, &r.ScheduledAt, &r.FinishedAt, &r.LatencyMs, &r.HTTPStatus, &r.Success, &r.ErrorCode); err != nil {
			return nil, err
		}
		r.ScheduledAt = r.ScheduledAt.UTC()
		r.FinishedAt = r.FinishedAt.UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}
