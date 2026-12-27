package domain

import (
	"slices"
	"strings"
)

// APIGrant is a repository whose GitHub API paths a task's grants open, and the actions that open them.
type APIGrant struct {
	Repo    Repo
	Actions []ForgeAction
}

// APIEntries are the entries of GitHub's API that actions open on repo, from actionAPI with {repo} as repo's
// owner/name. None for no action, and for push alone.
func APIEntries(repo Repo, actions []ForgeAction) []Entry {
	var out []Entry
	for _, a := range actions {
		for _, e := range actionAPI[a] {
			e.Methods = slices.Clone(e.Methods)
			e.Path = strings.ReplaceAll(e.Path, RepoMark, string(repo.Path))
			if !slices.ContainsFunc(out, func(o Entry) bool { return o.String() == e.String() }) {
				out = append(out, e)
			}
		}
	}
	return out
}

// APIGrants are the repositories besides its own that the task's access over reads opens GitHub API paths on: each one
// Task.Access gives an action on that the organisation's allowed repositories, as installed lists them, include. Its
// own repository goes by Settings alone. A repository with no action, or one Settings does not list, opens nothing.
// installed is called only when another repository has an action, so a task that reaches none never waits on GitHub.
func (t Task) APIGrants(reads ReadSet, installed func() ([]Repo, error)) ([]APIGrant, error) {
	var asked []TaskRepo
	for _, r := range t.GrantedIn(reads) {
		if a := t.Access(r, reads); len(a) > 0 && !sameRepo(r, t.Repo) {
			asked = append(asked, TaskRepo{Repo: r, Actions: a})
		}
	}
	if len(asked) == 0 {
		return nil, nil
	}
	listed, err := installed()
	if err != nil {
		return nil, err
	}
	var out []APIGrant
	for _, r := range asked {
		if slices.ContainsFunc(listed, func(i Repo) bool { return sameRepo(i, r.Repo) }) {
			out = append(out, APIGrant{Repo: r.Repo, Actions: slices.Clone(r.Actions)})
		}
	}
	return out, nil
}
