package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type StatusPage struct {
	ID        string
	Slug      string
	Title     string
	Enabled   bool
	Monitors  []StatusMonitor
	UpdatedAt time.Time
}

type StatusMonitor struct {
	MonitorID string
	Label     string
}

func (s *Store) GetStatusPage(ctx context.Context) (*StatusPage, error) {
	var p StatusPage
	err := s.Pool.QueryRow(ctx, `SELECT id::text, slug, title, enabled, updated_at FROM public_status_pages ORDER BY created_at ASC LIMIT 1`).
		Scan(&p.ID, &p.Slug, &p.Title, &p.Enabled, &p.UpdatedAt)
	if err != nil {
		return nil, mapError(err)
	}
	rows, err := s.Pool.Query(ctx, `SELECT monitor_id::text, label FROM public_status_monitors WHERE page_id=$1 ORDER BY label`, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sm StatusMonitor
		if err := rows.Scan(&sm.MonitorID, &sm.Label); err != nil {
			return nil, err
		}
		p.Monitors = append(p.Monitors, sm)
	}
	return &p, rows.Err()
}

func (s *Store) UpsertStatusPage(ctx context.Context, sp *StatusPage, now time.Time) error {
	now = now.UTC()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var existingID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM public_status_pages ORDER BY created_at ASC LIMIT 1 FOR UPDATE`).Scan(&existingID)
	if err != nil {
		if !isNoRows(err) {
			return err
		}
		sp.ID = uuid.NewString()
		_, err = tx.Exec(ctx, `INSERT INTO public_status_pages (id, slug, title, enabled, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$5)`,
			sp.ID, sp.Slug, sp.Title, sp.Enabled, now)
		if err != nil {
			return mapError(err)
		}
	} else {
		sp.ID = existingID
		_, err = tx.Exec(ctx, `UPDATE public_status_pages SET slug=$2, title=$3, enabled=$4, updated_at=$5 WHERE id=$1`,
			sp.ID, sp.Slug, sp.Title, sp.Enabled, now)
		if err != nil {
			return mapError(err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM public_status_monitors WHERE page_id=$1`, sp.ID); err != nil {
		return err
	}
	for _, m := range sp.Monitors {
		if _, err := tx.Exec(ctx, `INSERT INTO public_status_monitors (page_id, monitor_id, label) VALUES ($1,$2,$3)`, sp.ID, m.MonitorID, m.Label); err != nil {
			return mapError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	sp.UpdatedAt = now
	return nil
}

func (s *Store) GetPublicStatusPageBySlug(ctx context.Context, slug string) (*StatusPage, error) {
	var p StatusPage
	err := s.Pool.QueryRow(ctx, `SELECT id::text, slug, title, enabled, updated_at FROM public_status_pages WHERE slug=$1 AND enabled`, slug).
		Scan(&p.ID, &p.Slug, &p.Title, &p.Enabled, &p.UpdatedAt)
	if err != nil {
		return nil, mapError(err)
	}
	rows, err := s.Pool.Query(ctx, `SELECT monitor_id::text, label FROM public_status_monitors WHERE page_id=$1 ORDER BY label`, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sm StatusMonitor
		if err := rows.Scan(&sm.MonitorID, &sm.Label); err != nil {
			return nil, err
		}
		p.Monitors = append(p.Monitors, sm)
	}
	return &p, rows.Err()
}
