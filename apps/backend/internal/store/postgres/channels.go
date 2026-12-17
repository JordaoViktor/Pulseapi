package postgres

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/google/uuid"
)

func itoa(n int) string { return strconv.Itoa(n) }

type StoredChannel struct {
	ID         string
	Type       string
	Name       string
	Enabled    bool
	Cipher     []byte
	Nonce      []byte
	KeyVersion int
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (s *Store) ListChannels(ctx context.Context) ([]StoredChannel, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id::text, type, name, enabled, config_ciphertext, config_nonce, key_version, created_at, updated_at
		FROM notification_channels ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredChannel
	for rows.Next() {
		var c StoredChannel
		if err := rows.Scan(&c.ID, &c.Type, &c.Name, &c.Enabled, &c.Cipher, &c.Nonce, &c.KeyVersion, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id string) (*StoredChannel, error) {
	var c StoredChannel
	err := s.Pool.QueryRow(ctx, `
		SELECT id::text, type, name, enabled, config_ciphertext, config_nonce, key_version, created_at, updated_at
		FROM notification_channels WHERE id = $1`, id).
		Scan(&c.ID, &c.Type, &c.Name, &c.Enabled, &c.Cipher, &c.Nonce, &c.KeyVersion, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, mapError(err)
	}
	return &c, nil
}

func (s *Store) CreateChannel(ctx context.Context, c *StoredChannel, now time.Time) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO notification_channels (id, type, name, config_ciphertext, config_nonce, key_version, enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)`,
		c.ID, c.Type, c.Name, c.Cipher, c.Nonce, c.KeyVersion, c.Enabled, now.UTC())
	return mapError(err)
}

func (s *Store) UpdateChannel(ctx context.Context, c *StoredChannel, now time.Time) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE notification_channels SET type=$2, name=$3, enabled=$4, config_ciphertext=$5,
			config_nonce=$6, key_version=$7, updated_at=$8 WHERE id=$1`,
		c.ID, c.Type, c.Name, c.Enabled, c.Cipher, c.Nonce, c.KeyVersion, now.UTC())
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RotateChannelKeys re-encrypts every channel config from the provided old key(s) to newKey.
// Channels already readable with newKey are skipped so the command is safe to re-run.
func (s *Store) RotateChannelKeys(ctx context.Context, oldKeys [][]byte, newKey []byte, now time.Time) (rotated int, skipped int, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	type row struct {
		id     string
		cipher []byte
		nonce  []byte
		ver    int
	}
	rows, err := tx.Query(ctx, `SELECT id::text, config_ciphertext, config_nonce, key_version FROM notification_channels FOR UPDATE`)
	if err != nil {
		return 0, 0, err
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.cipher, &r.nonce, &r.ver); err != nil {
			rows.Close()
			return 0, 0, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, err
	}
	rows.Close()
	for _, r := range list {
		if _, err := notifications.DecryptConfig(newKey, r.cipher, r.nonce); err == nil {
			skipped++
			continue
		}
		var plain []byte
		decrypted := false
		for _, old := range oldKeys {
			if p, err := notifications.DecryptConfig(old, r.cipher, r.nonce); err == nil {
				plain = p
				decrypted = true
				break
			}
		}
		if !decrypted {
			return 0, 0, fmt.Errorf("channel %s: cannot decrypt with the provided old key(s)", r.id)
		}
		cipher, nonce, err := notifications.EncryptConfig(newKey, plain)
		if err != nil {
			return 0, 0, err
		}
		if _, err := tx.Exec(ctx, `UPDATE notification_channels SET config_ciphertext=$2, config_nonce=$3, key_version=$4, updated_at=$5 WHERE id=$1`,
			r.id, cipher, nonce, r.ver+1, now.UTC()); err != nil {
			return 0, 0, err
		}
		rotated++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return rotated, skipped, nil
}
