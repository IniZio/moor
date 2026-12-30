package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

func (s *Store) AddDeviceSignIn(ctx context.Context, d domain.DeviceSignIn) error {
	return wrapIf(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM device_signins WHERE expires_at <= $1", d.Started); err != nil {
			return err //nolint:wrapcheck // wrapped once below
		}
		_, err := tx.Exec(ctx, "INSERT INTO device_signins (user_code, device_hash, name, started_at, expires_at, purpose) VALUES ($1, $2, $3, $4, $5, $6)",
			d.UserCode, d.DeviceHash, d.Name, d.Started, d.Expires, string(d.For))
		return err //nolint:wrapcheck // wrapped once below
	}), "add a device sign-in")
}

func (s *Store) DeviceSignIn(ctx context.Context, userCode string, now time.Time) (domain.DeviceSignIn, error) {
	d := domain.DeviceSignIn{UserCode: userCode}
	err := s.db.QueryRow(ctx, "SELECT name, started_at, expires_at, purpose FROM device_signins WHERE user_code = $1 AND decision = '' AND expires_at > $2",
		userCode, now).Scan(&d.Name, &d.Started, &d.Expires, &d.For)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, fmt.Errorf("device sign-in: %w", domain.ErrNotFound)
	}
	return d, wrapIf(err, "read a device sign-in")
}

func (s *Store) DecideDeviceSignIn(ctx context.Context, userCode string, now time.Time, d domain.DeviceDecision, by domain.Person) error {
	tag, err := s.db.Exec(ctx, "UPDATE device_signins SET decision = $3, decided_by = $4 WHERE user_code = $1 AND decision = '' AND expires_at > $2",
		userCode, now, string(d), string(by))
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("device sign-in: %w", domain.ErrNotFound)
	}
	return wrapIf(err, "decide a device sign-in")
}

// TakeDeviceSignIn removes a decided sign-in as it reads it, so its session goes out once; an undecided one stays.
func (s *Store) TakeDeviceSignIn(ctx context.Context, hash []byte, now time.Time) (domain.DeviceSignIn, error) {
	var d domain.DeviceSignIn
	var decision, by string
	err := s.db.QueryRow(ctx, `WITH taken AS (
		DELETE FROM device_signins WHERE device_hash = $1 AND decision <> '' AND expires_at > $2 RETURNING user_code, decision, decided_by, purpose)
	SELECT user_code, decision, decided_by, purpose FROM taken
	UNION ALL SELECT user_code, decision, decided_by, purpose FROM device_signins WHERE device_hash = $1 AND decision = '' AND expires_at > $2`,
		hash, now).Scan(&d.UserCode, &decision, &by, &d.For)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, fmt.Errorf("device sign-in: %w", domain.ErrNotFound)
	}
	d.Decision, d.Person = domain.DeviceDecision(decision), domain.Person(by)
	return d, wrapIf(err, "take a device sign-in")
}
