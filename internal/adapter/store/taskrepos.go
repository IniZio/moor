package store

import (
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// rowRepo is one entry of a task row's repos column, its repository kept as the task's own repo_host and repo_path
// columns keep theirs, so a read takes back what was written.
type rowRepo struct {
	Host    string               `json:"host"`
	Path    string               `json:"path"`
	Actions []domain.ForgeAction `json:"actions"`
	// DefaultPaths are the push_default globs, none in a row written before they were kept.
	DefaultPaths []string `json:"default_paths,omitempty"`
	Commit       string   `json:"commit,omitempty"`
}

func rowReposOf(repos []domain.TaskRepo) []rowRepo {
	out := make([]rowRepo, len(repos))
	for i, r := range repos {
		out[i] = rowRepo{Host: string(r.Repo.Host), Path: string(r.Repo.Path), Actions: r.Actions, DefaultPaths: r.DefaultPaths, Commit: string(r.Commit)}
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
		out = append(out, domain.TaskRepo{Repo: domain.Repo{Host: domain.RepoHost(r.Host), Path: domain.RepoPath(r.Path)}, Actions: r.Actions, DefaultPaths: r.DefaultPaths, Commit: domain.Commit(r.Commit)})
	}
	return out, nil
}
