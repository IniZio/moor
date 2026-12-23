package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// copyKey is the key of a stored copy in lower case: GitHub reads Acme/Shop and acme/shop as one repository, and a
// push carries the spelling the agent typed.
func copyKey(arm domain.TaskID, repo domain.Repo) (string, string, string) {
	return string(arm), strings.ToLower(string(repo.Host)), strings.ToLower(string(repo.Path))
}

// LoadCopy is the stored copy of the repository of the arm run, and whether its version is above after. A copy
// nobody saved has version 0.
func (s *Store) LoadCopy(ctx context.Context, arm domain.TaskID, repo domain.Repo, after int64) (domain.CopySaved, bool, error) {
	a, h, p := copyKey(arm, repo)
	var c domain.CopySaved
	var seeded, made []byte
	err := s.db.QueryRow(ctx, "SELECT version, seeded, made, bundle FROM shadow_copies WHERE arm_run = $1 AND repo_host = $2 AND repo_path = $3",
		a, h, p).Scan(&c.Version, &seeded, &made, &c.Bundle)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.CopySaved{}, false, nil
	case err != nil:
		return domain.CopySaved{}, false, fmt.Errorf("the copy of %s for arm run %s: %w", repo, arm, err)
	case c.Version <= after:
		return domain.CopySaved{Version: c.Version}, false, nil
	}
	if seeded != nil {
		c.Seeded = &domain.CopySeed{}
		if err := json.Unmarshal(seeded, c.Seeded); err != nil {
			return domain.CopySaved{}, false, fmt.Errorf("the seed of the copy of %s for arm run %s: %w", repo, arm, err)
		}
	}
	if err := json.Unmarshal(made, &c.Made); err != nil {
		return domain.CopySaved{}, false, fmt.Errorf("the copy of %s for arm run %s: %w", repo, arm, err)
	}
	return c, true, nil
}

// SaveCopy stores c as version read+1 of the repository's copy for the arm run when the stored version is read, and
// gives that version. It gives a *domain.CopyMovedError with the stored version when it is not, and
// domain.ErrShadowShrinks when c lacks something the stored copy has. The write is one statement that holds only
// while the stored version is read, so two saves that read the same version cannot both win. The seed is kept from
// the first save that sends one.
func (s *Store) SaveCopy(ctx context.Context, arm domain.TaskID, repo domain.Repo, read int64, c domain.CopySaved) (int64, error) {
	a, h, p := copyKey(arm, repo)
	seeded, made, err := copyDocs(c)
	if err == nil {
		var moved *domain.CopyMovedError
		var version int64
		if version, err = s.saveCopy(ctx, [3]string{a, h, p}, read, c, seeded, made); !errors.As(err, &moved) {
			return version, wrapCopy(repo, arm, err)
		}
		return 0, moved
	}
	return 0, wrapCopy(repo, arm, err)
}

func wrapCopy(repo domain.Repo, arm domain.TaskID, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("the copy of %s for arm run %s: %w", repo, arm, err)
}

// copyDocs is the JSON of the seed, nil when c has none, and of what the arm made.
func copyDocs(c domain.CopySaved) (seeded, made []byte, err error) {
	if made, err = json.Marshal(c.Made); err != nil {
		return nil, nil, err //nolint:wrapcheck // the caller names the copy
	}
	if c.Seeded != nil {
		seeded, err = json.Marshal(c.Seeded)
	}
	return seeded, made, err //nolint:wrapcheck // the caller names the copy
}

func (s *Store) saveCopy(ctx context.Context, key [3]string, read int64, c domain.CopySaved, seeded, made []byte) (int64, error) {
	stored, kept, err := s.copyMade(ctx, key[0], key[1], key[2])
	switch {
	case err != nil:
		return 0, err
	case stored != read:
		return 0, &domain.CopyMovedError{Stored: stored}
	case stored > 0 && !c.Made.Covers(kept):
		// A version's content never changes, so the stored copy at the version read is the one to compare, and the
		// statement below still refuses if another save got in between.
		return 0, domain.ErrShadowShrinks
	}
	version, err := s.writeCopy(ctx, key, read, seeded, made, c.Bundle)
	if !errors.Is(err, pgx.ErrNoRows) {
		return version, err
	}
	now, _, err := s.copyMade(ctx, key[0], key[1], key[2])
	if err != nil {
		return 0, err
	}
	return 0, &domain.CopyMovedError{Stored: now}
}

// writeCopy inserts the first version of a copy, or adds one to the version read, and gives pgx.ErrNoRows when
// another save got there first.
func (s *Store) writeCopy(ctx context.Context, key [3]string, read int64, seeded, made, bundle []byte) (int64, error) {
	var version int64
	if read == 0 {
		err := s.db.QueryRow(ctx, `INSERT INTO shadow_copies (arm_run, repo_host, repo_path, version, seeded, made, bundle)
			VALUES ($1, $2, $3, 1, $4, $5, $6) ON CONFLICT DO NOTHING RETURNING version`, key[0], key[1], key[2], seeded, made, bundle).Scan(&version)
		return version, err //nolint:wrapcheck // SaveCopy names the copy
	}
	err := s.db.QueryRow(ctx, `UPDATE shadow_copies SET version = version + 1, seeded = COALESCE(seeded, $4), made = $5, bundle = $6, saved_at = now()
		WHERE arm_run = $1 AND repo_host = $2 AND repo_path = $3 AND version = $7 RETURNING version`, key[0], key[1], key[2], seeded, made, bundle, read).Scan(&version)
	return version, err //nolint:wrapcheck // SaveCopy names the copy
}

// copyMade is the stored version of a copy, 0 when there is none, with what its arm made.
func (s *Store) copyMade(ctx context.Context, arm, host, path string) (int64, domain.ShadowMade, error) {
	var version int64
	var doc []byte
	var made domain.ShadowMade
	err := s.db.QueryRow(ctx, "SELECT version, made FROM shadow_copies WHERE arm_run = $1 AND repo_host = $2 AND repo_path = $3", arm, host, path).Scan(&version, &doc)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, made, nil
	case err != nil:
		return 0, made, err //nolint:wrapcheck // the caller names the copy
	}
	return version, made, json.Unmarshal(doc, &made) //nolint:wrapcheck // the caller names the copy
}
