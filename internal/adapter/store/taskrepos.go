package store

import (
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// rowRepo is one entry of a task row's repos column.
type rowRepo struct {
	Repo    string               `json:"repo"`
	Actions []domain.ForgeAction `json:"actions"`
}

func rowReposOf(repos []domain.TaskRepo) []rowRepo {
	out := make([]rowRepo, len(repos))
	for i, r := range repos {
		out[i] = rowRepo{Repo: r.Repo.String(), Actions: r.Actions}
	}
	return out
}

func taskReposOf(b []byte) ([]domain.TaskRepo, error) {
	var rows []rowRepo
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	var out []domain.TaskRepo
	for _, r := range rows {
		repo, err := domain.ParseRepo(r.Repo)
		if err != nil {
			return nil, err //nolint:wrapcheck // the domain names the repository
		}
		out = append(out, domain.TaskRepo{Repo: repo, Actions: r.Actions})
	}
	return out, nil
}
