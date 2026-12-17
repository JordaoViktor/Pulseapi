package postgres

import (
	"context"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
)

type IncidentFilter struct {
	MonitorID  string
	State      string
	Limit      int
	CursorTime *time.Time
	CursorID   string
}

func (s *Store) ListIncidents(ctx context.Context, f IncidentFilter) ([]domain.Incident, bool, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	query := `SELECT i.id::text, i.monitor_id::text, m.name, i.opened_at, i.resolved_at,
		i.opening_reason, i.resolution_reason, i.last_failure_at
		FROM incidents i JOIN monitors m ON m.id = i.monitor_id
		WHERE ($1 = '' OR i.monitor_id = $1::uuid)`
	args := []any{f.MonitorID, f.Limit + 1}
	switch f.State {
	case "open":
		query += ` AND i.resolved_at IS NULL`
	case "resolved":
		query += ` AND i.resolved_at IS NOT NULL`
	}
	if f.CursorTime != nil && f.CursorID != "" {
		query += ` AND (i.opened_at, i.id) < ($3, $4::uuid)`
		args = append(args, f.CursorTime.UTC(), f.CursorID)
	}
	query += ` ORDER BY i.opened_at DESC, i.id DESC LIMIT $2`
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []domain.Incident
	for rows.Next() {
		var i domain.Incident
		if err := rows.Scan(&i.ID, &i.MonitorID, &i.MonitorName, &i.OpenedAt, &i.ResolvedAt, &i.OpeningReason, &i.ResolutionReason, &i.LastFailureAt); err != nil {
			return nil, false, err
		}
		i.OpenedAt = i.OpenedAt.UTC()
		i.LastFailureAt = i.LastFailureAt.UTC()
		if i.ResolvedAt != nil {
			t := i.ResolvedAt.UTC()
			i.ResolvedAt = &t
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > f.Limit
	if hasMore {
		out = out[:f.Limit]
	}
	return out, hasMore, nil
}

func (s *Store) GetIncident(ctx context.Context, id string) (*domain.Incident, []domain.Delivery, error) {
	var inc domain.Incident
	err := s.Pool.QueryRow(ctx, `
		SELECT i.id::text, i.monitor_id::text, m.name, i.opened_at, i.resolved_at,
			i.opening_reason, i.resolution_reason, i.last_failure_at
		FROM incidents i JOIN monitors m ON m.id = i.monitor_id WHERE i.id = $1`, id).
		Scan(&inc.ID, &inc.MonitorID, &inc.MonitorName, &inc.OpenedAt, &inc.ResolvedAt, &inc.OpeningReason, &inc.ResolutionReason, &inc.LastFailureAt)
	if err != nil {
		return nil, nil, mapError(err)
	}
	inc.OpenedAt = inc.OpenedAt.UTC()
	inc.LastFailureAt = inc.LastFailureAt.UTC()
	if inc.ResolvedAt != nil {
		t := inc.ResolvedAt.UTC()
		inc.ResolvedAt = &t
	}
	deliveries, err := s.listDeliveries(ctx, `WHERE d.incident_id = $1`, 100, id)
	if err != nil {
		return nil, nil, err
	}
	return &inc, deliveries, nil
}

func (s *Store) ListDeliveries(ctx context.Context, limit int) ([]domain.Delivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.listDeliveries(ctx, ``, limit)
}

func (s *Store) listDeliveries(ctx context.Context, where string, limit int, args ...any) ([]domain.Delivery, error) {
	query := `SELECT d.id::text, d.incident_id::text, d.channel_id::text, c.name, c.type, d.event_type,
		d.status, d.attempts, d.last_error, d.sent_at, d.created_at
		FROM notification_deliveries d JOIN notification_channels c ON c.id = d.channel_id ` + where + `
		ORDER BY d.created_at DESC LIMIT ` + itoa(limit)
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Delivery
	for rows.Next() {
		var d domain.Delivery
		if err := rows.Scan(&d.ID, &d.IncidentID, &d.ChannelID, &d.ChannelName, &d.ChannelType, &d.EventType, &d.Status, &d.Attempts, &d.LastError, &d.SentAt, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.CreatedAt = d.CreatedAt.UTC()
		if d.SentAt != nil {
			t := d.SentAt.UTC()
			d.SentAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetPublicIncidents(ctx context.Context, monitorIDs []string, since time.Time, limit int) ([]domain.Incident, error) {
	if len(monitorIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT i.id::text, i.monitor_id::text, i.opened_at, i.resolved_at, i.opening_reason, i.resolution_reason, i.last_failure_at
		FROM incidents i
		WHERE i.monitor_id = ANY($1::uuid[]) AND i.opened_at >= $2
		ORDER BY i.opened_at DESC LIMIT $3`, monitorIDs, since.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Incident
	for rows.Next() {
		var i domain.Incident
		if err := rows.Scan(&i.ID, &i.MonitorID, &i.OpenedAt, &i.ResolvedAt, &i.OpeningReason, &i.ResolutionReason, &i.LastFailureAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) CountOpenIncidents(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM incidents WHERE resolved_at IS NULL`).Scan(&n)
	return n, err
}
