package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SavePending keeps a sign-in sent to the forge, and drops those started before stale.
func (s *Store) SavePending(ctx context.Context, p domain.PendingSignIn, stale time.Time) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM sign_in_states WHERE created_at < $1", stale); err != nil {
		return fmt.Errorf("drop old sign-ins: %w", err)
	}
	if _, err := s.db.Exec(ctx, "INSERT INTO sign_in_states (state, verifier, return_to, created_at) VALUES ($1, $2, $3, $4)",
		p.State, p.Verifier, p.Return, p.At); err != nil {
		return fmt.Errorf("save a sign-in: %w", err)
	}
	return nil
}

// StaleSignIns drops sign-ins started before stale and lists the sessions last used before idle or started before aged.
func (s *Store) StaleSignIns(ctx context.Context, stale, idle, aged time.Time) ([][]byte, error) {
	if _, err := s.db.Exec(ctx, "DELETE FROM sign_in_states WHERE created_at < $1", stale); err != nil {
		return nil, fmt.Errorf("drop old sign-ins: %w", err)
	}
	rows, err := s.db.Query(ctx, "SELECT id FROM sign_in_sessions WHERE used_at <= $1 OR started_at <= $2", idle, aged)
	if err != nil {
		return nil, fmt.Errorf("list ended sessions: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, fmt.Errorf("list ended sessions: %w", err)
	}
	return ids, nil
}

// TakePending removes the sign-in of state, so it is used once, and returns it when it started since since.
func (s *Store) TakePending(ctx context.Context, state []byte, since time.Time) (domain.PendingSignIn, error) {
	p := domain.PendingSignIn{State: state}
	err := s.db.QueryRow(ctx, "DELETE FROM sign_in_states WHERE state = $1 RETURNING verifier, return_to, created_at", state).
		Scan(&p.Verifier, &p.Return, &p.At)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || (err == nil && p.At.Before(since)):
		return domain.PendingSignIn{}, fmt.Errorf("sign-in state: %w", domain.ErrNotFound)
	case err != nil:
		return domain.PendingSignIn{}, fmt.Errorf("take a sign-in: %w", err)
	}
	return p, nil
}

// SignIn saves the person with their new pair, adds the session and links their GitHub account, in one transaction.
func (s *Store) SignIn(ctx context.Context, a domain.ForgeAccount, t domain.SealedTokens, ss domain.SignInSession) error {
	return s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `INSERT INTO people (forge_host, forge_user_id, login, name, tokens, key_id, access_ends, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (forge_host, forge_user_id) DO UPDATE SET login = EXCLUDED.login, name = EXCLUDED.name,
				tokens = EXCLUDED.tokens, key_id = EXCLUDED.key_id, access_ends = EXCLUDED.access_ends, updated_at = EXCLUDED.updated_at`,
			a.Host, a.ID, a.Login, a.Name, t.Sealed, t.KeyID, endsOrNull(t.AccessEnds), ss.Started); err != nil {
			return fmt.Errorf("save %s: %w", a.Login, err)
		}
		if _, err := tx.db.Exec(ctx, "INSERT INTO sign_in_sessions (id, forge_host, forge_user_id, started_at, used_at) VALUES ($1, $2, $3, $4, $5)",
			ss.ID, a.Host, a.ID, ss.Started, ss.Used); err != nil {
			return fmt.Errorf("add a session of %s: %w", a.Login, err)
		}
		_, err := tx.link(ctx, domain.GitHubAccount(a), a.Key(), ss.Started)
		return err
	})
}

// Session reads a session with its person.
func (s *Store) Session(ctx context.Context, id []byte) (domain.SignInSession, error) {
	ss := domain.SignInSession{ID: id}
	var ends *time.Time
	err := s.db.QueryRow(ctx, `SELECT p.forge_host, p.forge_user_id, p.login, p.name, s.started_at, s.used_at, p.access_ends
		FROM sign_in_sessions s JOIN people p USING (forge_host, forge_user_id) WHERE s.id = $1`, id).
		Scan(&ss.Account.Host, &ss.Account.ID, &ss.Account.Login, &ss.Account.Name, &ss.Started, &ss.Used, &ends)
	if errors.Is(err, pgx.ErrNoRows) {
		return ss, fmt.Errorf("session: %w", domain.ErrNotFound)
	}
	if err != nil {
		return ss, fmt.Errorf("read a session: %w", err)
	}
	if ends != nil {
		ss.AccessEnds = *ends
	}
	return ss, nil
}

func (s *Store) Touch(ctx context.Context, id []byte, at time.Time) error {
	if _, err := s.db.Exec(ctx, "UPDATE sign_in_sessions SET used_at = $2 WHERE id = $1", id, at); err != nil {
		return fmt.Errorf("touch a session: %w", err)
	}
	return nil
}

// EndSession removes a session. When the person has no other, their pair is dropped and returned with true.
func (s *Store) EndSession(ctx context.Context, id []byte) (domain.SealedTokens, bool, error) {
	var pair domain.SealedTokens
	var last bool
	err := s.InTx(ctx, func(tx *Store) error {
		var a domain.ForgeAccount
		err := tx.db.QueryRow(ctx, "DELETE FROM sign_in_sessions WHERE id = $1 RETURNING forge_host, forge_user_id", id).Scan(&a.Host, &a.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("end a session: %w", err)
		}
		if pair, err = tx.lockedPair(ctx, a); err != nil {
			return err
		}
		if err := tx.db.QueryRow(ctx, "SELECT NOT EXISTS (SELECT 1 FROM sign_in_sessions WHERE forge_host = $1 AND forge_user_id = $2)",
			a.Host, a.ID).Scan(&last); err != nil || !last {
			return wrapIf(err, "count sessions")
		}
		return tx.dropPair(ctx, a)
	})
	return pair, last, err
}

// EndAll removes every session of the person and drops their pair.
func (s *Store) EndAll(ctx context.Context, a domain.ForgeAccount) error {
	return s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, "DELETE FROM sign_in_sessions WHERE forge_host = $1 AND forge_user_id = $2", a.Host, a.ID); err != nil {
			return fmt.Errorf("end the sessions of %s: %w", a.Login, err)
		}
		return tx.dropPair(ctx, a)
	})
}

// RefreshTokens runs fn with the person's row locked until it returns, so replicas refresh one at a time.
func (s *Store) RefreshTokens(ctx context.Context, a domain.ForgeAccount, fn func(domain.SealedTokens) (domain.SealedTokens, error)) error {
	return s.InTx(ctx, func(tx *Store) error {
		cur, err := tx.lockedPair(ctx, a)
		if err != nil || len(cur.Sealed) == 0 {
			return err
		}
		next, err := fn(cur)
		if err != nil {
			return err
		}
		if _, err := tx.db.Exec(ctx, "UPDATE people SET tokens = $3, key_id = $4, access_ends = $5 WHERE forge_host = $1 AND forge_user_id = $2",
			a.Host, a.ID, next.Sealed, next.KeyID, endsOrNull(next.AccessEnds)); err != nil {
			return fmt.Errorf("save the tokens of %s: %w", a.Login, err)
		}
		return nil
	})
}

func (s *Store) lockedPair(ctx context.Context, a domain.ForgeAccount) (domain.SealedTokens, error) {
	var t domain.SealedTokens
	var keyID *string
	var ends *time.Time
	err := s.db.QueryRow(ctx, "SELECT tokens, key_id, access_ends FROM people WHERE forge_host = $1 AND forge_user_id = $2 FOR UPDATE",
		a.Host, a.ID).Scan(&t.Sealed, &keyID, &ends)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, nil
	}
	if err != nil {
		return t, fmt.Errorf("lock the tokens of %s/%s: %w", a.Host, a.ID, err)
	}
	if keyID != nil {
		t.KeyID = *keyID
	}
	if ends != nil {
		t.AccessEnds = *ends
	}
	return t, nil
}

func (s *Store) dropPair(ctx context.Context, a domain.ForgeAccount) error {
	if _, err := s.db.Exec(ctx, "UPDATE people SET tokens = NULL, key_id = NULL, access_ends = NULL WHERE forge_host = $1 AND forge_user_id = $2",
		a.Host, a.ID); err != nil {
		return fmt.Errorf("drop the tokens of %s/%s: %w", a.Host, a.ID, err)
	}
	return nil
}

func endsOrNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func wrapIf(err error, what string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
