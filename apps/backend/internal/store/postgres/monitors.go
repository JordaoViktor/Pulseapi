package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/google/uuid"
)

const monitorColumns = `id::text, name, url, method, interval_seconds, timeout_ms,
	expected_status_min, expected_status_max, enabled, next_check_at, config_version, state,
	failure_streak, success_streak, failure_threshold, recovery_threshold, tls_warn_days,
	tls_not_after, tls_warned_for, follow_redirects, last_checked_at, created_at, updated_at`

func scanMonitor(row interface{ Scan(...any) error }) (*domain.Monitor, error) {
	var m domain.Monitor
	err := row.Scan(
		&m.ID, &m.Name, &m.URL, &m.Method, &m.IntervalSeconds, &m.TimeoutMs,
		&m.ExpectedStatusMin, &m.ExpectedStatusMax, &m.Enabled, &m.NextCheckAt, &m.ConfigVersion, &m.State,
		&m.FailureStreak, &m.SuccessStreak, &m.FailureThreshold, &m.RecoveryThreshold, &m.TLSWarnDays,
		&m.TLSNotAfter, &m.TLSWarnedFor, &m.FollowRedirects, &m.LastCheckedAt, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, mapError(err)
	}
	m.NextCheckAt = m.NextCheckAt.UTC()
	m.CreatedAt = m.CreatedAt.UTC()
	m.UpdatedAt = m.UpdatedAt.UTC()
	if m.LastCheckedAt != nil {
		t := m.LastCheckedAt.UTC()
		m.LastCheckedAt = &t
	}
	return &m, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (s *Store) ListMonitors(ctx context.Context, search, state string) ([]domain.Monitor, error) {
	pattern := "%" + escapeLike(strings.TrimSpace(search)) + "%"
	rows, err := s.Pool.Query(ctx, `
		SELECT `+monitorColumns+`
		FROM monitors
		WHERE ($1 = '' OR name ILIKE $2 ESCAPE '\' OR url ILIKE $2 ESCAPE '\')
		  AND ($3 = '' OR state = $3)
		ORDER BY created_at DESC, id DESC
		LIMIT 200`, strings.TrimSpace(search), pattern, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Monitor
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out))
	for _, m := range out {
		ids = append(ids, m.ID)
	}
	bindings, err := s.loadMonitorChannels(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].ChannelIDs = normalizeIDs(bindings[out[i].ID])
	}
	return out, nil
}

func (s *Store) loadMonitorChannels(ctx context.Context, monitorIDs []string) (map[string][]string, error) {
	res := map[string][]string{}
	if len(monitorIDs) == 0 {
		return res, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT monitor_id::text, channel_id::text FROM monitor_channels
		WHERE monitor_id = ANY($1::uuid[]) ORDER BY channel_id`, monitorIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var mid, cid string
		if err := rows.Scan(&mid, &cid); err != nil {
			return nil, err
		}
		res[mid] = append(res[mid], cid)
	}
	return res, rows.Err()
}

func (s *Store) GetMonitor(ctx context.Context, id string) (*domain.Monitor, error) {
	m, err := scanMonitor(s.Pool.QueryRow(ctx, `SELECT `+monitorColumns+` FROM monitors WHERE id = $1`, id))
	if err != nil {
		return nil, err
	}
	bindings, err := s.loadMonitorChannels(ctx, []string{m.ID})
	if err != nil {
		return nil, err
	}
	m.ChannelIDs = normalizeIDs(bindings[m.ID])
	return m, nil
}

func (s *Store) CreateMonitor(ctx context.Context, m *domain.Monitor, channelIDs []string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	now := m.CreatedAt.UTC()
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO monitors (id, name, url, method, interval_seconds, timeout_ms,
			expected_status_min, expected_status_max, enabled, next_check_at, config_version, state,
			failure_streak, success_streak, failure_threshold, recovery_threshold, tls_warn_days,
			follow_redirects, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1,$11,0,0,$12,$13,$14,$15,$16,$16)`,
		m.ID, m.Name, m.URL, m.Method, m.IntervalSeconds, m.TimeoutMs,
		m.ExpectedStatusMin, m.ExpectedStatusMax, m.Enabled, m.NextCheckAt.UTC(), m.State,
		m.FailureThreshold, m.RecoveryThreshold, m.TLSWarnDays, m.FollowRedirects, now)
	if err != nil {
		return mapError(err)
	}
	if err := replaceMonitorChannels(ctx, tx, m.ID, channelIDs); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	m.ChannelIDs = normalizeIDs(channelIDs)
	m.CreatedAt = now
	m.UpdatedAt = now
	m.ConfigVersion = 1
	return nil
}

func normalizeIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

func replaceMonitorChannels(ctx context.Context, q Querier, monitorID string, channelIDs []string) error {
	if _, err := q.Exec(ctx, `DELETE FROM monitor_channels WHERE monitor_id = $1`, monitorID); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, cid := range channelIDs {
		if cid == "" {
			continue
		}
		if _, dup := seen[cid]; dup {
			continue
		}
		seen[cid] = struct{}{}
		if _, err := q.Exec(ctx, `INSERT INTO monitor_channels (monitor_id, channel_id) VALUES ($1,$2)`, monitorID, cid); err != nil {
			return mapError(err)
		}
	}
	return nil
}

// UpdateMonitor applies configuration changes in a transaction. Major changes bump config_version,
// reset streaks, supersede pending jobs for the old config and schedule an immediate check.
func (s *Store) UpdateMonitor(ctx context.Context, m *domain.Monitor, major bool, channelIDs []string, now time.Time) (*domain.Monitor, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	current, err := scanMonitor(tx.QueryRow(ctx, `SELECT `+monitorColumns+` FROM monitors WHERE id = $1 FOR UPDATE`, m.ID))
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	m.ConfigVersion = current.ConfigVersion
	m.State = current.State
	m.FailureStreak = current.FailureStreak
	m.SuccessStreak = current.SuccessStreak
	m.NextCheckAt = current.NextCheckAt
	m.Enabled = current.Enabled
	m.LastCheckedAt = current.LastCheckedAt
	m.TLSNotAfter = current.TLSNotAfter
	m.TLSWarnedFor = current.TLSWarnedFor
	m.CreatedAt = current.CreatedAt

	if major {
		m.ConfigVersion = current.ConfigVersion + 1
		m.FailureStreak = 0
		m.SuccessStreak = 0
		m.NextCheckAt = now
		if current.State != domain.StateDown && current.State != domain.StatePaused {
			m.State = domain.StatePending
		}
		if _, err := tx.Exec(ctx, `
			UPDATE check_jobs SET state = 'cancelled', updated_at = $2
			WHERE monitor_id = $1 AND config_version < $3 AND state IN ('pending', 'dead')`,
			m.ID, now, m.ConfigVersion); err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE monitors SET name=$2, url=$3, method=$4, interval_seconds=$5, timeout_ms=$6,
			expected_status_min=$7, expected_status_max=$8, config_version=$9, state=$10,
			failure_streak=$11, success_streak=$12, failure_threshold=$13, recovery_threshold=$14,
			tls_warn_days=$15, follow_redirects=$16, next_check_at=$17, updated_at=$18
		WHERE id = $1`,
		m.ID, m.Name, m.URL, m.Method, m.IntervalSeconds, m.TimeoutMs,
		m.ExpectedStatusMin, m.ExpectedStatusMax, m.ConfigVersion, m.State,
		m.FailureStreak, m.SuccessStreak, m.FailureThreshold, m.RecoveryThreshold,
		m.TLSWarnDays, m.FollowRedirects, m.NextCheckAt.UTC(), now)
	if err != nil {
		return nil, mapError(err)
	}
	if err := replaceMonitorChannels(ctx, tx, m.ID, channelIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	m.UpdatedAt = now
	m.ChannelIDs = normalizeIDs(channelIDs)
	return m, nil
}

func (s *Store) PauseMonitor(ctx context.Context, id string, now time.Time) (*domain.Monitor, *domain.Incident, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	now = now.UTC()

	m, err := scanMonitor(tx.QueryRow(ctx, `SELECT `+monitorColumns+` FROM monitors WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE monitors SET enabled = false, state = 'paused', failure_streak = 0, success_streak = 0, updated_at = $2
		WHERE id = $1`, id, now); err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE check_jobs SET state = 'cancelled', updated_at = $2
		WHERE monitor_id = $1 AND state = 'pending'`, id, now); err != nil {
		return nil, nil, err
	}
	var inc *domain.Incident
	row := tx.QueryRow(ctx, `
		UPDATE incidents SET resolved_at = $2, resolution_reason = 'paused'
		WHERE monitor_id = $1 AND resolved_at IS NULL
		RETURNING id::text, monitor_id::text, opened_at, resolved_at, opening_reason, resolution_reason, last_failure_at`, id, now)
	var got domain.Incident
	if err := row.Scan(&got.ID, &got.MonitorID, &got.OpenedAt, &got.ResolvedAt, &got.OpeningReason, &got.ResolutionReason, &got.LastFailureAt); err == nil {
		got.MonitorName = m.Name
		inc = &got
		if err := insertIncidentResolvedOutbox(ctx, tx, m, got, "paused"); err != nil {
			return nil, nil, err
		}
	} else if !isNoRows(err) {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	m.Enabled = false
	m.State = domain.StatePaused
	m.FailureStreak = 0
	m.SuccessStreak = 0
	m.UpdatedAt = now
	return m, inc, nil
}

func (s *Store) ResumeMonitor(ctx context.Context, id string, now time.Time) (*domain.Monitor, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	now = now.UTC()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM monitors WHERE id = $1 FOR UPDATE`, id); err != nil {
		return nil, mapError(err)
	}
	m, err := scanMonitor(tx.QueryRow(ctx, `
		UPDATE monitors SET enabled = true, state = 'pending', failure_streak = 0, success_streak = 0,
			next_check_at = $2, updated_at = $2
		WHERE id = $1
		RETURNING `+monitorColumns, id, now))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) DeleteMonitor(ctx context.Context, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM monitors WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

func insertIncidentResolvedOutbox(ctx context.Context, q Querier, m *domain.Monitor, inc domain.Incident, reason string) error {
	dur := int(inc.ResolvedAt.Sub(inc.OpenedAt).Seconds())
	if dur < 0 {
		dur = 0
	}
	payload := notifications.IncidentPayload{
		IncidentID:      inc.ID,
		MonitorID:       m.ID,
		MonitorName:     m.Name,
		Reason:          reason,
		OpenedAt:        inc.OpenedAt.UTC(),
		ResolvedAt:      inc.ResolvedAt,
		DurationSeconds: &dur,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO outbox_events (id, type, payload, dedupe_key, state, available_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'pending', $5, $5, $5)
		ON CONFLICT (dedupe_key) DO NOTHING`,
		uuid.NewString(), notifications.EventIncidentResolved, raw, "incident.resolved:"+inc.ID, inc.ResolvedAt.UTC())
	return err
}

func isNoRows(err error) bool {
	return mapError(err) == ErrNotFound
}

type MonitorSeed struct {
	ID                string
	Name              string
	URL               string
	Method            string
	IntervalSeconds   int
	TimeoutMs         int
	ExpectedStatusMin int
	ExpectedStatusMax int
	Enabled           bool
}

func (s *Store) CreateDemoMonitor(ctx context.Context, seed *MonitorSeed, channelIDs []string, now time.Time) error {
	m := &domain.Monitor{
		ID: seed.ID, Name: seed.Name, URL: seed.URL, Method: seed.Method,
		IntervalSeconds: seed.IntervalSeconds, TimeoutMs: seed.TimeoutMs,
		ExpectedStatusMin: seed.ExpectedStatusMin, ExpectedStatusMax: seed.ExpectedStatusMax,
		Enabled: seed.Enabled, NextCheckAt: now, State: domain.StatePending,
		FailureThreshold: 3, RecoveryThreshold: 2, TLSWarnDays: 14, FollowRedirects: false,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.CreateMonitor(ctx, m, channelIDs); err != nil {
		return err
	}
	seed.ID = m.ID
	return nil
}
