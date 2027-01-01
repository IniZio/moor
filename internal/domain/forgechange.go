package domain

import (
	"slices"
	"strings"
)

// GrantChange is how the forge actions a task holds on one repository move under new grants.
type GrantChange struct {
	Repo           Repo
	Added, Removed []ForgeAction
	// AddedPaths and RemovedPaths are how the push_default globs on Repo move.
	AddedPaths, RemovedPaths   []string
	AddedPushes, RemovedPushes []string
}

func (c GrantChange) moves() bool {
	return len(c.Added)+len(c.Removed)+len(c.AddedPaths)+len(c.RemovedPaths)+len(c.AddedPushes)+len(c.RemovedPushes) > 0
}

func (c GrantChange) adds() bool { return len(c.Added)+len(c.AddedPaths)+len(c.AddedPushes) > 0 }

func ruleTexts(rules []PushRule) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		out[i] = r.String()
	}
	return out
}

// AccessChange is what t's grants become under grants: the repositories it then reaches, as ResolveGrants makes them,
// and each repository whose actions that moves. Applying a task spec writes the one, and its card shows the other.
func (t Task) AccessChange(grants []ForgeGrant) ([]TaskRepo, []GrantChange, error) {
	next, err := ResolveGrants(grants, t.Repo)
	if err != nil {
		return nil, nil, err
	}
	var out []GrantChange
	for _, r := range next {
		was, wasPaths, wasRules := t.PlainGrant(r.Repo), t.defaultPaths(r.Repo), ruleTexts(t.pushRules(r.Repo))
		now, rules := r.PlainActions(), ruleTexts(r.Pushes)
		c := GrantChange{
			Repo: r.Repo, Added: without(now, was), Removed: without(was, now),
			AddedPaths: without(r.DefaultPaths, wasPaths), RemovedPaths: without(wasPaths, r.DefaultPaths),
			AddedPushes: without(rules, wasRules), RemovedPushes: without(wasRules, rules),
		}
		if c.moves() {
			out = append(out, c)
		}
	}
	for _, r := range t.Repos {
		if len(r.Actions)+len(r.DefaultPaths)+len(r.Pushes) > 0 && !slices.ContainsFunc(next, func(n TaskRepo) bool { return sameRepo(n.Repo, r.Repo) }) {
			out = append(out, GrantChange{Repo: r.Repo, Removed: slices.Clone(r.PlainActions()), RemovedPaths: slices.Clone(r.DefaultPaths), RemovedPushes: ruleTexts(r.Pushes)})
		}
	}
	return next, out, nil
}

// AccessLines says each change in plain words, a line each, as "Adds read on example-org/docs-site", then the lines of
// hosts, or that there is none.
func AccessLines(changes []GrantChange, hosts []string) []string {
	out := append(GrantLines(changes), hosts...)
	if len(out) == 0 {
		return []string{"No change to access."}
	}
	return out
}

// GrantLines says each change in plain words, a line each, and nothing when there is none.
func GrantLines(changes []GrantChange) []string {
	var out []string
	for _, c := range changes {
		out = append(out, c.lines()...)
	}
	return out
}

func (c GrantChange) lines() []string {
	on := " on " + shownRepo(c.Repo)
	var out []string
	if len(c.Added) > 0 {
		out = append(out, "Adds "+actionList(c.Added)+on)
	}
	if len(c.Removed) > 0 {
		out = append(out, "Removes "+actionList(c.Removed)+on)
	}
	if len(c.AddedPaths) > 0 {
		out = append(out, "Adds default branch push of "+strings.Join(c.AddedPaths, ", ")+on)
	}
	if len(c.RemovedPaths) > 0 {
		out = append(out, "Removes default branch push of "+strings.Join(c.RemovedPaths, ", ")+on)
	}
	for _, r := range c.AddedPushes {
		out = append(out, "Adds push to "+r+on)
	}
	for _, r := range c.RemovedPushes {
		out = append(out, "Removes push to "+r+on)
	}
	return out
}

func without[T comparable](have, drop []T) []T {
	var out []T
	for _, a := range have {
		if !slices.Contains(drop, a) {
			out = append(out, a)
		}
	}
	return out
}

// GrantRefusal says why the person who sees with s may not make changes, or nothing when they may: each repository
// they add an action on needs what starting a task there needs. Taking actions away needs nothing.
func GrantRefusal(changes []GrantChange, s Sight) string {
	return grantRefusal(changes, s.StartRefusal)
}

func grantRefusal(changes []GrantChange, refusal func(Repo) string) string {
	for _, c := range changes {
		if !c.adds() {
			continue
		}
		if why := refusal(c.Repo); why != "" {
			granted := "default branch push of " + strings.Join(c.AddedPaths, ", ")
			switch {
			case len(c.Added) > 0:
				granted = actionList(c.Added)
			case len(c.AddedPushes) > 0:
				granted = "push to " + strings.Join(c.AddedPushes, "; ")
			}
			return "This change grants " + granted + " on " + shownRepo(c.Repo) + ", which you cannot grant: " + why
		}
	}
	return ""
}

func actionList(actions []ForgeAction) string {
	words := make([]string, len(actions))
	for i, a := range actions {
		words[i] = string(a)
	}
	if n := len(words); n > 1 {
		return strings.Join(words[:n-1], ", ") + " and " + words[n-1]
	}
	return strings.Join(words, "")
}

// PlainGrant is the actions t holds on repo, push only when it is granted outright and not only by push rules.
func (t Task) PlainGrant(repo Repo) []ForgeAction {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].PlainActions()
	}
	return nil
}

func (t Task) pushRules(repo Repo) []PushRule {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].Pushes
	}
	return nil
}

func (t Task) defaultPaths(repo Repo) []string {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].DefaultPaths
	}
	return nil
}
