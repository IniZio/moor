package store

import (
	"encoding/json"
	"fmt"
	"slices"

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
	// Pushes are the push rules, and RuleOnly is set when they alone give the task push, none in a row written before.
	// Actions then hold no push, so a portal of an earlier release, which reads no rule, gives none.
	Pushes   []rowRule `json:"pushes,omitempty"`
	RuleOnly bool      `json:"rule_only,omitempty"`
	Commit   string    `json:"commit,omitempty"`
}

type rowRule struct {
	Branches []string `json:"branches"`
	Paths    []string `json:"paths,omitempty"`
}

func rowReposOf(repos []domain.TaskRepo) []rowRepo {
	out := make([]rowRepo, len(repos))
	for i, r := range repos {
		out[i] = rowRepo{Host: string(r.Repo.Host), Path: string(r.Repo.Path), Actions: r.PlainActions(), DefaultPaths: r.DefaultPaths, RuleOnly: r.RuleOnly, Commit: string(r.Commit)}
		for _, p := range r.Pushes {
			out[i].Pushes = append(out[i].Pushes, rowRule{Branches: p.Branches, Paths: p.Paths})
		}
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
		t := domain.TaskRepo{Repo: domain.Repo{Host: domain.RepoHost(r.Host), Path: domain.RepoPath(r.Path)}, Actions: r.Actions, DefaultPaths: r.DefaultPaths, RuleOnly: r.RuleOnly, Commit: domain.Commit(r.Commit)}
		for _, p := range r.Pushes {
			t.Pushes = append(t.Pushes, domain.PushRule{Branches: p.Branches, Paths: p.Paths})
		}
		if t.RuleOnly = len(t.Pushes) > 0 && (r.RuleOnly || !slices.Contains(t.Actions, domain.ForgePush)); t.RuleOnly {
			t.Actions = append(slices.DeleteFunc(slices.Clone(t.Actions), func(a domain.ForgeAction) bool { return a == domain.ForgePush }), domain.ForgePush)
		}
		out = append(out, t)
	}
	return out, nil
}
