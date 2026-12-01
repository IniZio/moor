package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// AddServiceToken keeps a service token by the hash of its value, and domain.ErrExists for a name already taken.
func (s *Store) AddServiceToken(ctx context.Context, t domain.ServiceToken, hash []byte) error {
	tag, err := s.db.Exec(ctx, "INSERT INTO service_tokens (name, token_hash, created_by, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (name) DO NOTHING",
		t.Name, hash, string(t.CreatedBy), t.CreatedAt)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("service token %s: %w", t.Name, domain.ErrExists)
	}
	return wrapIf(err, "add a service token")
}

func (s *Store) ServiceTokens(ctx context.Context) ([]domain.ServiceToken, error) {
	rows, err := s.db.Query(ctx, "SELECT name, created_by, created_at FROM service_tokens ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list service tokens: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ServiceToken, error) {
		var t domain.ServiceToken
		return t, wrapIf(row.Scan(&t.Name, &t.CreatedBy, &t.CreatedAt), "read a service token")
	})
	return out, wrapIf(err, "list service tokens")
}

// DropServiceToken removes a service token, and domain.ErrNotFound for none of that name.
func (s *Store) DropServiceToken(ctx context.Context, name string) error {
	tag, err := s.db.Exec(ctx, "DELETE FROM service_tokens WHERE name = $1", name)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("service token %s: %w", name, domain.ErrNotFound)
	}
	return wrapIf(err, "drop a service token")
}

// ServiceTokenName is the name of the token whose value hashes to hash, and domain.ErrNotFound for none.
func (s *Store) ServiceTokenName(ctx context.Context, hash []byte) (string, error) {
	var name string
	err := s.db.QueryRow(ctx, "SELECT name FROM service_tokens WHERE token_hash = $1", hash).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("service token: %w", domain.ErrNotFound)
	}
	return name, wrapIf(err, "read a service token")
}
