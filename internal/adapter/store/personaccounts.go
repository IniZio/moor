package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// PersonOf is the person an account is linked to, and false when nobody linked it.
func (s *Store) PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error) {
	var p domain.Person
	err := s.db.QueryRow(ctx, "SELECT person FROM person_accounts WHERE surface = $1 AND account_id = $2", a.Surface, a.ID).Scan(&p)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("read who %s account %s is: %w", a.Surface, a.ID, err)
	}
	return p, true, nil
}

// Link links the account to the person at at. An account is one row, and a link never moves: an account linked to
// another person stays theirs, Link writes nothing and gives domain.ErrAccountTaken. Linking an account the person
// already holds keeps its row and takes the login the surface gave last.
func (s *Store) Link(ctx context.Context, a domain.Account, p domain.Person, at time.Time) error {
	linked, err := s.link(ctx, a, p, at)
	if err == nil && !linked {
		err = fmt.Errorf("link %s account %s: %w", a.Surface, a.ID, domain.ErrAccountTaken)
	}
	return err
}

// link is Link saying whether the account is the person's after it, false when another person holds it.
func (s *Store) link(ctx context.Context, a domain.Account, p domain.Person, at time.Time) (bool, error) {
	tag, err := s.db.Exec(ctx, `INSERT INTO person_accounts (surface, account_id, person, login, linked_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (surface, account_id) DO UPDATE SET login = EXCLUDED.login WHERE person_accounts.person = EXCLUDED.person`,
		a.Surface, a.ID, p, a.Login, at.UTC())
	if err != nil {
		return false, fmt.Errorf("link %s account %s: %w", a.Surface, a.ID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// AccountsOf are the accounts linked to the person, the newest first.
func (s *Store) AccountsOf(ctx context.Context, p domain.Person) ([]domain.Account, error) {
	rows, err := s.db.Query(ctx, "SELECT surface, account_id, login FROM person_accounts WHERE person = $1 ORDER BY linked_at DESC, account_id", p)
	if err != nil {
		return nil, fmt.Errorf("read the accounts of %s: %w", p, err)
	}
	var out []domain.Account
	var a domain.Account
	if _, err := pgx.ForEachRow(rows, []any{&a.Surface, &a.ID, &a.Login}, func() error {
		out = append(out, a)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read the accounts of %s: %w", p, err)
	}
	return out, nil
}

// Unlink drops the account's link when it is the person's, and gives domain.ErrNotFound when it is not.
func (s *Store) Unlink(ctx context.Context, p domain.Person, a domain.Account) error {
	tag, err := s.db.Exec(ctx, "DELETE FROM person_accounts WHERE surface = $1 AND account_id = $2 AND person = $3", a.Surface, a.ID, p)
	if err != nil {
		return fmt.Errorf("unlink %s account %s: %w", a.Surface, a.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s account %s of %s: %w", a.Surface, a.ID, p, domain.ErrNotFound)
	}
	return nil
}
