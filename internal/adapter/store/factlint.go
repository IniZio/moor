package store

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// FactLintBase keeps commit as the home's first fact lint commit unless one is kept, and gives the kept one.
func (s *Store) FactLintBase(ctx context.Context, home domain.Repo, commit domain.Commit) (domain.Commit, error) {
	_, err := s.db.Exec(ctx, `INSERT INTO fact_lint_bases (repo, commit) VALUES ($1, $2) ON CONFLICT (repo) DO NOTHING`, home.String(), string(commit))
	if err != nil {
		return "", fmt.Errorf("record the fact lint base of %s: %w", home, err)
	}
	var base domain.Commit
	if err := s.db.QueryRow(ctx, `SELECT commit FROM fact_lint_bases WHERE repo = $1`, home.String()).Scan(&base); err != nil {
		return "", fmt.Errorf("the fact lint base of %s: %w", home, err)
	}
	return base, nil
}
