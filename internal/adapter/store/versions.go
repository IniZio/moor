package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// versionTable is a table of versioned documents: one row per version of each key, in column keyCol.
type versionTable struct{ name, keyCol string }

var (
	repoSpecs = versionTable{"repo_specs", "repo"}
	taskSpecs = versionTable{"task_specs", "file"}
)

// insertVersion adds v as version base+1 of key's document in t, refusing any base but the newest.
func insertVersion(ctx context.Context, tx pgx.Tx, t versionTable, key string, base int, v domain.SettingsVersion) (domain.SettingsVersion, error) {
	var newest int
	if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT coalesce(max(version), 0) FROM %s WHERE %s = $1", t.name, t.keyCol), key).Scan(&newest); err != nil {
		return v, fmt.Errorf("newest %s version: %w", t.name, err)
	}
	if newest != base {
		return v, fmt.Errorf("base %d, newest %d: %w", base, newest, domain.ErrStaleSettings)
	}
	v.N, v.SavedAt = base+1, v.SavedAt.UTC()
	_, err := tx.Exec(ctx, fmt.Sprintf("INSERT INTO %s (%s, version, text, sha, note, saved_by, saved_at) VALUES ($1, $2, $3, $4, $5, $6, $7)", t.name, t.keyCol),
		key, v.N, v.Text, domain.RepoSpecSha(v.Text), v.Note, v.SavedBy, v.SavedAt)
	if err != nil {
		return v, unique(err, t.name+" version", domain.ErrStaleSettings)
	}
	return v, nil
}
