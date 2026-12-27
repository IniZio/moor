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

// APIGrants are the repositories besides its own that the task's grants open GitHub API paths on: each one with an
// action granted that the organisation's allowed repositories, installed, list. Its own repository goes by Settings
// alone. A repository with no action, or one Settings does not list, opens nothing.
func (t Task) APIGrants(installed []Repo) []APIGrant {
	var out []APIGrant
	for _, r := range t.Repos {
		if len(r.Actions) == 0 || sameRepo(r.Repo, t.Repo) || !slices.ContainsFunc(installed, func(i Repo) bool { return sameRepo(i, r.Repo) }) {
			continue
		}
		out = append(out, APIGrant{Repo: r.Repo, Actions: slices.Clone(r.Actions)})
	}
	return out
}
