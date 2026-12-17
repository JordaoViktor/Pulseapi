package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/google/uuid"
)

type OutboxEvent struct {
	ID           string
	Type         string
	Payload      json.RawMessage
	DedupeKey    string
	State        string
	Attempts     int
	AvailableAt  time.Time
	LeaseOwner   string
	LeaseToken   string
	LeaseExpires *time.Time
	LastError    *string
	CreatedAt    time.Time
}

func (s *Store) ClaimOutboxEvents(ctx context.Context, owner, leaseToken string, leaseDuration time.Duration, now time.Time, batch int) ([]OutboxEvent, error) {
	if batch <= 0 {
		batch = 20
	}
	now = now.UTC()
	rows, err := s.Pool.Query(ctx, `
		UPDATE outbox_events o SET state='processing', lease_owner=$1, lease_token=$2,
			lease_expires_at=$3, updated_at=$4
		WHERE o.id IN (
			SELECT id FROM outbox_events
			WHERE (state='pending' AND available_at <= $4)
			   OR (state='processing' AND lease_expires_at IS NOT NULL AND lease_expires_at < $4)
			ORDER BY available_at ASC, id ASC LIMIT $5 FOR UPDATE SKIP LOCKED
		)
		RETURNING o.id::text, o.type, o.payload, o.dedupe_key, o.state, o.attempts, o.available_at,
			coalesce(o.lease_owner,''), coalesce(o.lease_token::text,''), o.lease_expires_at, o.last_error, o.created_at`,
		owner, leaseToken, now.Add(leaseDuration), now, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxEvent
	for rows.Next() {
		var e OutboxEvent
		if err := rows.Scan(&e.ID, &e.Type, &e.Payload, &e.DedupeKey, &e.State, &e.Attempts, &e.AvailableAt,
			&e.LeaseOwner, &e.LeaseToken, &e.LeaseExpires, &e.LastError, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CompleteOutboxEvent(ctx context.Context, id, leaseToken string, now time.Time) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE outbox_events SET state='done', attempts=attempts+1, lease_owner=NULL, lease_token=NULL,
			lease_expires_at=NULL, last_error=NULL, updated_at=$3
		WHERE id=$1 AND state='processing' AND lease_token=$2`, id, leaseToken, now.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) FailOutboxEvent(ctx context.Context, id, leaseToken, errMsg string, nextAt, now time.Time) error {
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE outbox_events SET
			state = CASE WHEN attempts + 1 >= 5 THEN 'dead' ELSE 'pending' END,
			attempts = attempts + 1,
			available_at = CASE WHEN attempts + 1 >= 5 THEN available_at ELSE $4 END,
			lease_owner=NULL, lease_token=NULL, lease_expires_at=NULL,
			last_error=$3, updated_at=$5
		WHERE id=$1 AND state='processing' AND lease_token=$2`, id, leaseToken, errMsg, nextAt.UTC(), now.UTC())
	return err
}

// EventChannelTargets resolves enabled channels bound to the event target.
func (s *Store) EventChannelTargets(ctx context.Context, e OutboxEvent) ([]string, error) {
	var monitorID, channelID string
	switch e.Type {
	case notifications.EventChannelTest:
		var p notifications.TestPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return nil, err
		}
		channelID = p.ChannelID
	case notifications.EventIncidentOpened, notifications.EventIncidentResolved:
		var p notifications.IncidentPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return nil, err
		}
		monitorID = p.MonitorID
	case notifications.EventTLSExpiring:
		var p notifications.TLSPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return nil, err
		}
		monitorID = p.MonitorID
	default:
		return nil, nil
	}
	if channelID != "" {
		rows, err := s.Pool.Query(ctx, `SELECT id::text FROM notification_channels WHERE id=$1 AND enabled`, channelID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			out = append(out, id)
		}
		return out, rows.Err()
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT c.id::text FROM notification_channels c
		JOIN monitor_channels mc ON mc.channel_id = c.id
		WHERE mc.monitor_id = $1 AND c.enabled
		ORDER BY c.id`, monitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) InsertDelivery(ctx context.Context, outboxEventID string, incidentID *string, channelID, eventType, dedupeKey string, now time.Time) (bool, string, error) {
	id := uuid.NewString()
	var returned string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO notification_deliveries (id, outbox_event_id, incident_id, channel_id, event_type, dedupe_key, status, next_attempt_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'pending',$7,$7,$7)
		ON CONFLICT (dedupe_key, channel_id) DO NOTHING RETURNING id::text`,
		id, outboxEventID, incidentID, channelID, eventType, dedupeKey, now.UTC()).Scan(&returned)
	if err != nil {
		if isNoRows(err) {
			return false, "", nil
		}
		return false, "", err
	}
	return true, returned, nil
}

type DeliveryWork struct {
	ID           string
	EventType    string
	DedupeKey    string
	IncidentID   *string
	Attempts     int
	EventPayload json.RawMessage
	Channel      StoredChannel
}

// ClaimDueDeliveries leases due pending deliveries by bumping next_attempt_at and attempts.
func (s *Store) ClaimDueDeliveries(ctx context.Context, now time.Time, lease time.Duration, batch int) ([]DeliveryWork, error) {
	if batch <= 0 {
		batch = 10
	}
	now = now.UTC()
	rows, err := s.Pool.Query(ctx, `
		UPDATE notification_deliveries d SET attempts = d.attempts + 1, next_attempt_at = $1, updated_at = $2
		FROM outbox_events o, notification_channels c
		WHERE d.outbox_event_id = o.id AND d.channel_id = c.id
		  AND d.id IN (
			SELECT d2.id FROM notification_deliveries d2
			WHERE d2.status = 'pending' AND d2.next_attempt_at <= $2
			ORDER BY d2.next_attempt_at ASC, d2.id ASC LIMIT $3 FOR UPDATE SKIP LOCKED
		  )
		RETURNING d.id::text, d.event_type, d.dedupe_key, coalesce(d.incident_id::text,''), d.attempts,
			o.payload, c.id::text, c.type, c.name, c.enabled, c.config_ciphertext, c.config_nonce, c.key_version, c.created_at, c.updated_at`,
		now.Add(lease), now, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeliveryWork
	for rows.Next() {
		var w DeliveryWork
		var incID string
		var ch StoredChannel
		if err := rows.Scan(&w.ID, &w.EventType, &w.DedupeKey, &incID, &w.Attempts, &w.EventPayload,
			&ch.ID, &ch.Type, &ch.Name, &ch.Enabled, &ch.Cipher, &ch.Nonce, &ch.KeyVersion, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		if incID != "" {
			id := incID
			w.IncidentID = &id
		}
		w.Channel = ch
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) MarkDeliveryResult(ctx context.Context, id, status string, lastError *string, nextAttemptAt, sentAt *time.Time, now time.Time) error {
	if lastError != nil && len(*lastError) > 500 {
		msg := (*lastError)[:500]
		lastError = &msg
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE notification_deliveries SET status=$2, last_error=$3,
			next_attempt_at = COALESCE($4, next_attempt_at), sent_at=$5, updated_at=$6
		WHERE id=$1`, id, status, lastError, nextAttemptAt, sentAt, now.UTC())
	return err
}

func (s *Store) HasRecentOutboxEvent(ctx context.Context, eventType, channelID string, since time.Time) (bool, error) {
	var exists bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM outbox_events
			WHERE type = $1 AND payload->>'channel_id' = $2 AND created_at > $3
		)`, eventType, channelID, since.UTC()).Scan(&exists)
	return exists, err
}

func (s *Store) CreateOutboxEvent(ctx context.Context, eventType string, payload any, dedupeKey string, now time.Time) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO outbox_events (id, type, payload, dedupe_key, state, available_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'pending', $5, $5, $5)`,
		id, eventType, raw, dedupeKey, now.UTC())
	if err != nil {
		return "", mapError(err)
	}
	return id, nil
}
