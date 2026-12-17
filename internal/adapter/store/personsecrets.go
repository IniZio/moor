package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SetPersonSecret stores person's own sealed value of the connection sec.Key.
// It moves the secret generation on, so the proxies of the person's tasks read it afresh.
func (s *Store) SetPersonSecret(ctx context.Context, person domain.Person, sec domain.SealedSecret) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO person_secrets (person, connection, value, key_id, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (person, connection) DO UPDATE SET value = $3, key_id = $4, updated_at = $5`,
			person, sec.Key, sec.Ciphertext, sec.KeyID, sec.UpdatedAt.UTC()); err != nil {
			return err //nolint:wrapcheck // wrapped once below
		}
		return nextGeneration(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("store a person's secret of %q: %w", sec.Key, err)
	}
	return nil
}

// PersonSecret is person's own sealed value of the connection, ErrNotFound when they stored none.
func (s *Store) PersonSecret(ctx context.Context, person domain.Person, connection string) (domain.SealedSecret, error) {
	sec := domain.SealedSecret{Key: connection}
	err := s.db.QueryRow(ctx, "SELECT value, key_id, updated_at FROM person_secrets WHERE person = $1 AND connection = $2", person, connection).
		Scan(&sec.Ciphertext, &sec.KeyID, &sec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SealedSecret{}, fmt.Errorf("a person's secret of %q: %w", connection, domain.ErrNotFound)
	}
	if err != nil {
		return domain.SealedSecret{}, fmt.Errorf("a person's secret of %q: %w", connection, err)
	}
	sec.UpdatedAt = sec.UpdatedAt.UTC()
	return sec, nil
}

// PersonSecrets are the connections person stored a value of, each with when, never the value.
func (s *Store) PersonSecrets(ctx context.Context, person domain.Person) (map[string]time.Time, error) {
	rows, err := s.db.Query(ctx, "SELECT connection, updated_at FROM person_secrets WHERE person = $1", person)
	if err != nil {
		return nil, fmt.Errorf("a person's secrets: %w", err)
	}
	out := map[string]time.Time{}
	var conn string
	var at time.Time
	if _, err := pgx.ForEachRow(rows, []any{&conn, &at}, func() error {
		out[conn] = at.UTC()
		return nil
	}); err != nil {
		return nil, fmt.Errorf("a person's secrets: %w", err)
	}
	return out, nil
}

// DeletePersonSecret drops person's own value of the connection, ErrNotFound when they stored none, and moves the
// secret generation on.
func (s *Store) DeletePersonSecret(ctx context.Context, person domain.Person, connection string) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM person_secrets WHERE person = $1 AND connection = $2", person, connection)
		if err != nil {
			return err //nolint:wrapcheck // wrapped once below
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		return nextGeneration(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("delete a person's secret of %q: %w", connection, err)
	}
	return nil
}
