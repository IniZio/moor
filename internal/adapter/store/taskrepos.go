package store

import (
	"bytes"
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

// ownerlessRepos is the repos column of a task that owns no repository of its own: an object, where any other task's is a
// list of rowRepo. A portal of an earlier release reads the column as a list alone, so it refuses the whole row and serves
// such a task nothing, rather than taking it for an ordinary task on the organisation home and serving it the home's
// settings while a rollout runs both releases.
type ownerlessRepos struct {
	OwnsNoRepo bool      `json:"owns_no_repo"`
	Repos      []rowRepo `json:"repos"`
}

// reposColumn is the repos column of t.
func reposColumn(t domain.Task) ([]byte, error) {
	if t.OwnsNoRepo {
		return json.Marshal(ownerlessRepos{OwnsNoRepo: true, Repos: rowReposOf(t.Repos)}) //nolint:wrapcheck // the caller names the task
	}
	return json.Marshal(rowReposOf(t.Repos)) //nolint:wrapcheck // the caller names the task
}

// reposOfColumn reads a repos column: the repositories, and whether the task owns no repository of its own.
func reposOfColumn(b []byte) ([]domain.TaskRepo, bool, error) {
	if trimmed := bytes.TrimSpace(b); len(trimmed) == 0 || trimmed[0] != '{' {
		repos, err := taskReposOf(b)
		return repos, false, err
	}
	var o ownerlessRepos
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, false, fmt.Errorf("decode: %w", err)
	}
	list, err := json.Marshal(o.Repos)
	if err != nil {
		return nil, false, fmt.Errorf("decode: %w", err)
	}
	repos, err := taskReposOf(list)
	return repos, o.OwnsNoRepo, err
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
