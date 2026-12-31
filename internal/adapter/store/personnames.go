package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SaveName keeps the name p's last sign-in gave, empty for none.
func (s *Store) SaveName(ctx context.Context, p domain.Person, name string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO person_names (person, name) VALUES ($1, $2)
		ON CONFLICT (person) DO UPDATE SET name = EXCLUDED.name`, string(p), name)
	if err != nil {
		return fmt.Errorf("save the name of %s: %w", p, err)
	}
	return nil
}

// Names reads the names the sign-ins of keys gave, leaving out a person with none.
func (s *Store) Names(ctx context.Context, keys []domain.Person) (map[domain.Person]string, error) {
	ps := make([]string, len(keys))
	for i, k := range keys {
		ps[i] = string(k)
	}
	rows, err := s.db.Query(ctx, `SELECT person, name FROM person_names WHERE person = ANY ($1) AND name <> ''`, ps)
	if err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
	out := map[domain.Person]string{}
	var p domain.Person
	var name string
	_, err = pgx.ForEachRow(rows, []any{&p, &name}, func() error {
		out[p] = name
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
	return out, nil
}
