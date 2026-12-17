package postgres

import (
	"context"
	"time"
)

func (s *Store) BootstrapAdmin(ctx context.Context, email, passwordHash string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO users (email, password_hash) VALUES ($1, $2)
		ON CONFLICT (email) DO NOTHING`, email, passwordHash)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type User struct {
	ID           string
	Email        string
	PasswordHash string
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	err := s.Pool.QueryRow(ctx, `SELECT id::text, email, password_hash FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash)
	if err != nil {
		return nil, mapError(err)
	}
	return &u, nil
}

func (s *Store) CreateSession(ctx context.Context, userID, tokenHash string, expiresAt, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at, created_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $4)`, tokenHash, userID, expiresAt.UTC(), now.UTC())
	return err
}

func (s *Store) GetSessionUser(ctx context.Context, tokenHash string, now time.Time) (userID, email string, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT s.user_id::text, u.email
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2`,
		tokenHash, now.UTC()).Scan(&userID, &email)
	if err != nil {
		return "", "", mapError(err)
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE token_hash = $1`, tokenHash, now.UTC())
	return userID, email, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash string, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash, now.UTC())
	return err
}

func (s *Store) CleanupSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < $1 OR revoked_at IS NOT NULL AND revoked_at < $1`, now.Add(-7*24*time.Hour).UTC())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
