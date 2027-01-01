package domain

import (
	"fmt"
	"slices"
	"strings"
)

// ForgeAction is what a task spec's permissions let its tasks do on their own repository.
type ForgeAction string

const (
	ForgeRead        ForgeAction = "read"
	ForgePush        ForgeAction = "push"
	ForgePullRequest ForgeAction = "pull_request"
	ForgeComment     ForgeAction = "comment"
	ForgeReview      ForgeAction = "review"
	ForgeLabel       ForgeAction = "label"
	ForgeAlerts      ForgeAction = "alerts"
)

// AreaAccess is the level a forge token asks for one area: none, read or write, which order as their text does.
type AreaAccess string

const (
	AccessRead  AreaAccess = "read"
	AccessWrite AreaAccess = "write"
)

// ForgeScope is what a task's forge token asks, by area. The zero scope asks nothing: the task gets no token. Contents
// and PullRequests are required areas. Checks, Statuses and Alerts are optional, as Area.Optional says: a token asks
// each only where the installation holds it, so an App not yet granted them still gives the task its token.
type ForgeScope struct {
	Contents     AreaAccess
	PullRequests AreaAccess
	Checks       AreaAccess
	Statuses     AreaAccess
	Alerts       AreaAccess
}

// actionScopes are the token areas each action needs. Any action reads, CI results too; push writes contents, and the
// pull request actions write pull requests, since a comment on a pull request takes pull_requests: write. Alerts reads
// the repository and its Dependabot alerts, and no more: only that word asks for the alerts.
var actionScopes = map[ForgeAction]ForgeScope{
	ForgeRead:        {Contents: AccessRead, PullRequests: AccessRead, Checks: AccessRead, Statuses: AccessRead},
	ForgePush:        {Contents: AccessWrite, PullRequests: AccessRead, Checks: AccessRead, Statuses: AccessRead},
	ForgePullRequest: {Contents: AccessRead, PullRequests: AccessWrite, Checks: AccessRead, Statuses: AccessRead},
	ForgeComment:     {Contents: AccessRead, PullRequests: AccessWrite, Checks: AccessRead, Statuses: AccessRead},
	ForgeReview:      {Contents: AccessRead, PullRequests: AccessWrite, Checks: AccessRead, Statuses: AccessRead},
	ForgeLabel:       {Contents: AccessRead, PullRequests: AccessWrite, Checks: AccessRead, Statuses: AccessRead},
	ForgeAlerts:      {Contents: AccessRead, Alerts: AccessRead},
}

// actionAPI is what each action opens of a repository's GitHub API, as entries whose {repo} is that repository: the
// table for every repository besides its own that a task is granted, within what Settings allow there. Every action
// but push reads, as actionScopes says. Alerts opens only the repository's Dependabot alerts, which the task's own repository
// has inside Settings' GET /repos/{repo}/**. Opening a pull request also opens the pulls path to POST. Comments, reviews and labels go by GraphQL, which the
// rule's graphql_mutations judge, so they open no REST write. Push is git and opens no API path.
var actionAPI = map[ForgeAction][]Entry{
	ForgeRead:        {apiRead},
	ForgePush:        nil,
	ForgePullRequest: {apiRead, {Methods: []Method{"GET", "POST"}, Path: "/repos/{repo}/pulls"}},
	ForgeComment:     {apiRead},
	ForgeReview:      {apiRead},
	ForgeLabel:       {apiRead},
	ForgeAlerts:      {{Methods: []Method{"GET"}, Path: "/repos/{repo}/dependabot/alerts"}},
}

var apiRead = Entry{Methods: []Method{"GET"}, Path: "/repos/{repo}/**"}

// ParseForgeAction accepts one of the actions a spec's permissions may name.
func ParseForgeAction(s string) (ForgeAction, error) {
	if _, ok := actionScopes[ForgeAction(s)]; ok {
		return ForgeAction(s), nil
	}
	return "", fmt.Errorf("%w: unknown GitHub access %q", ErrBadTaskSpec, s)
}

// ValidateForge refuses an unknown or repeated action, and pull_request without push, which has nothing to open from.
func ValidateForge(actions []ForgeAction) error {
	for i, a := range actions {
		if _, err := ParseForgeAction(string(a)); err != nil {
			return err
		}
		if slices.Contains(actions[:i], a) {
			return fmt.Errorf("%w: repeated GitHub access %q", ErrBadTaskSpec, a)
		}
	}
	if slices.Contains(actions, ForgePullRequest) && !slices.Contains(actions, ForgePush) {
		return fmt.Errorf("%w: GitHub access pull_request needs push, to have a branch to open from", ErrBadTaskSpec)
	}
	return nil
}

// ScopeOf is the scope that does every action, none for none.
func ScopeOf(actions []ForgeAction) ForgeScope {
	var s ForgeScope
	for _, a := range actions {
		s = s.Union(actionScopes[a])
	}
	return s
}

// None is true for the scope that asks nothing.
func (s ForgeScope) None() bool { return s == ForgeScope{} }

// ReadOnly is the scope with every area it asks at read level.
func (s ForgeScope) ReadOnly() ForgeScope {
	for _, d := range areaDocs {
		if *s.area(d.area) == AccessWrite {
			*s.area(d.area) = AccessRead
		}
	}
	return s
}

// String names the areas the scope asks, as a person reads them: "contents: write and pull requests: read".
func (s ForgeScope) String() string { return AsksText(s.Asks()) }

// ForgeGrant is one entry of a task spec's permissions.forge: the actions it grants on Repo, or with Here, the "." key,
// on the repository the run was started on.
type ForgeGrant struct {
	Here    bool
	Repo    Repo
	Actions []ForgeAction
	// DefaultPaths are the spec's permissions.push_default globs on the repository, the old spelling of a push rule
	// for its default branch: a push may fast-forward it when every path it changes matches one. None leaves the
	// default branch closed.
	DefaultPaths []string
	// Pushes are the push rules the grant holds besides plain push, which Actions holds as push. A grant with rules
	// and no plain push pushes only where they allow.
	Pushes []PushRule
}

// PushRule allows a push to each branch it names, fast-forward only, changing only paths a glob of Paths matches, or any
// path when it has none. The named branches may be the default branch, which no push may update otherwise.
type PushRule struct {
	Branches []string
	Paths    []string
}

func (r PushRule) String() string {
	out := strings.Join(r.Branches, ", ")
	if len(r.Paths) > 0 {
		out += ", only " + strings.Join(r.Paths, ", ")
	}
	return out
}

// Reach are the actions the grant's token must do: Actions, and push when only its rules give it.
func (g ForgeGrant) Reach() []ForgeAction {
	if len(g.Pushes) == 0 || slices.Contains(g.Actions, ForgePush) {
		return g.Actions
	}
	return append(slices.Clone(g.Actions), ForgePush)
}

// TaskRepo is one repository a task reaches on its forge and the actions granted there, none for a started repository
// its grants leave out.
type TaskRepo struct {
	Repo    Repo
	Actions []ForgeAction
	// DefaultPaths are the push_default globs granted on Repo, none for its default branch closed.
	DefaultPaths []string
	Pushes       []PushRule
	// RuleOnly is set when Actions holds push only for the rules: the task pushes where a rule allows, and nowhere else.
	RuleOnly bool
	// Commit is the commit the start fixed the task's read of Repo to, empty when the task reads the default branch's
	// head as its lock is made. It is never set for the repository the task was started on, whose commit is the task's.
	Commit Commit
}

// ValidateGrants refuses an entry with bad actions, and a second entry whose repository has the name of an earlier one.
func ValidateGrants(grants []ForgeGrant) error {
	for i, g := range grants {
		if err := g.validate(); err != nil {
			return err
		}
		for _, o := range grants[:i] {
			if !g.Here && !o.Here && strings.EqualFold(g.Repo.Name(), o.Repo.Name()) {
				return sameName(g.Repo, o.Repo)
			}
		}
	}
	return nil
}

func (g ForgeGrant) key() string {
	if g.Here {
		return "."
	}
	return g.Repo.String()
}

// ResolveGrants is the repositories a run started on started reaches: started first, then each named entry, "." giving
// its actions to started.
func ResolveGrants(grants []ForgeGrant, started Repo) ([]TaskRepo, error) {
	if err := hereClash(grants, started); err != nil {
		return nil, err
	}
	out := []TaskRepo{{Repo: started}}
	plain := map[int]bool{}
	for _, g := range grants {
		r := g.Repo
		if g.Here {
			r = started
		}
		i := slices.IndexFunc(out, func(t TaskRepo) bool { return sameRepo(t.Repo, r) })
		if i < 0 {
			out = append(out, TaskRepo{Repo: r})
			i = len(out) - 1
		}
		out[i].Actions = union(out[i].Actions, g.Reach())
		out[i].DefaultPaths = union(out[i].DefaultPaths, g.DefaultPaths)
		out[i].Pushes = unionRules(out[i].Pushes, g.Pushes)
		plain[i] = plain[i] || slices.Contains(g.Actions, ForgePush)
	}
	for i := range out {
		out[i].RuleOnly = len(out[i].Pushes) > 0 && !plain[i]
	}
	return out, nil
}

// hereClash refuses a "." that resolves to another repository with the name of a named entry.
func hereClash(grants []ForgeGrant, started Repo) error {
	if !slices.ContainsFunc(grants, func(g ForgeGrant) bool { return g.Here }) {
		return nil
	}
	for _, g := range grants {
		if !g.Here && !sameRepo(g.Repo, started) && strings.EqualFold(g.Repo.Name(), started.Name()) {
			return sameName(started, g.Repo)
		}
	}
	return nil
}

// sameName is the refusal of two forge entries whose repositories share a name, which asks for a name.
func sameName(a, b Repo) error {
	return fmt.Errorf("%w: permissions.forge entries %s and %s are both named %s, and moor cannot tell them apart: ask for a name to grant both",
		ErrBadTaskSpec, a.Path, b.Path, a.Name())
}

func unionRules(have, more []PushRule) []PushRule {
	for _, r := range more {
		if !slices.ContainsFunc(have, func(h PushRule) bool { return slices.Equal(h.Branches, r.Branches) && slices.Equal(h.Paths, r.Paths) }) {
			have = append(have, PushRule{Branches: slices.Clone(r.Branches), Paths: slices.Clone(r.Paths)})
		}
	}
	return have
}

func union[T comparable](have, more []T) []T {
	for _, a := range more {
		if !slices.Contains(have, a) {
			have = append(have, a)
		}
	}
	return have
}

// SpecRef names the task's spec: its saved spec's name, else its own spec's file, stored or not.
func (t Task) SpecRef() SpecName {
	if t.Spec != nil {
		return t.Spec.Name
	}
	return SpecName(OwnSpecFile(t.ID))
}

// GrantsOf is the grants that ResolveGrants turns into repos on started, each repository granted no action left out.
func GrantsOf(repos []TaskRepo, started Repo) []ForgeGrant {
	var out []ForgeGrant
	for _, r := range repos {
		if len(r.Actions) == 0 {
			continue
		}
		g := ForgeGrant{Repo: r.Repo, Actions: slices.Clone(r.PlainActions()), DefaultPaths: slices.Clone(r.DefaultPaths), Pushes: unionRules(nil, r.Pushes)}
		if sameRepo(r.Repo, started) {
			g = ForgeGrant{Here: true, Actions: g.Actions, DefaultPaths: g.DefaultPaths, Pushes: g.Pushes}
		}
		out = append(out, g)
	}
	return out
}

// PlainActions are the actions the spec lists as they are: Actions, less the push that only its rules give. A stored
// row keeps these, so a portal of an earlier release, which reads no rule, reads no push from a rule.
func (r TaskRepo) PlainActions() []ForgeAction {
	if !r.RuleOnly {
		return r.Actions
	}
	return without(r.Actions, []ForgeAction{ForgePush})
}

// WithoutPushRules is t as a proxy that judges no push rule, one of an earlier release, must be given it: read and
// no push on each repository whose grant has a push rule, plain push beside it too, since that proxy would let a push
// through where the rule does not reach.
func (t Task) WithoutPushRules() Task {
	repos := slices.Clone(t.Repos)
	for i, r := range repos {
		if len(r.Pushes) == 0 {
			continue
		}
		repos[i].Actions = union([]ForgeAction{ForgeRead}, without(r.Actions, []ForgeAction{ForgePush}))
		repos[i].Pushes, repos[i].RuleOnly = nil, false
	}
	t.Repos = repos
	return t
}

// shownRepo is how a person reads repo: owner/name on the default forge, else with its host.
func shownRepo(repo Repo) string {
	if repo.Host != DefaultRepoHost {
		return repo.String()
	}
	return string(repo.Path)
}

// PushesOwn is true when the task's grant on its own repository gives push, plain or by a push rule.
func (t Task) PushesOwn() bool { return slices.Contains(t.Grant(t.Repo), ForgePush) }

// Grant is the actions the task may do on repo, none for a repository it was not granted.
func (t Task) Grant(repo Repo) []ForgeAction {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].Actions
	}
	return nil
}

// DefaultPushes are the task's push_default grants and push rules, which its Box proxy judges a push by.
func (t Task) DefaultPushes() []DefaultPush {
	var out []DefaultPush
	for _, r := range t.Repos {
		if len(r.DefaultPaths)+len(r.Pushes) > 0 {
			out = append(out, DefaultPush{Repo: r.Repo, Paths: slices.Clone(r.DefaultPaths), Rules: unionRules(nil, r.Pushes), Only: r.RuleOnly})
		}
	}
	return out
}

// validate refuses bad actions, push_default globs on a repository the grant gives no push, a bad glob, and push rules
// with no branch, with a bad glob, or beside push_default.
func (g ForgeGrant) validate() error {
	if err := ValidateForge(g.Actions); err != nil {
		return fmt.Errorf("forge %s: %w", g.key(), err)
	}
	if err := g.validateRules(); err != nil {
		return err
	}
	if len(g.DefaultPaths) > 0 && !slices.Contains(g.Actions, ForgePush) {
		return fmt.Errorf("%w: push_default %s needs push in permissions.forge %s", ErrBadTaskSpec, g.key(), g.key())
	}
	if i := slices.IndexFunc(g.DefaultPaths, func(p string) bool { return !pathGlob(p) }); i >= 0 {
		return fmt.Errorf("%w: push_default %s path %q must be a path from the repository's root, where * is text within one segment and ** alone is any segments", ErrBadTaskSpec, g.key(), g.DefaultPaths[i])
	}
	return nil
}

func (g ForgeGrant) validateRules() error {
	if len(g.Pushes) > 0 && len(g.DefaultPaths) > 0 {
		return fmt.Errorf("%w: %s has a push rule in permissions.forge and a push_default entry: use the push rule alone, with the default branch's name", ErrBadTaskSpec, g.key())
	}
	for _, r := range g.Pushes {
		if len(r.Branches) == 0 {
			return fmt.Errorf("%w: a push rule on %s lists no branches: give branches: [name]", ErrBadTaskSpec, g.key())
		}
		if i := slices.IndexFunc(r.Branches, func(b string) bool { return strings.TrimSpace(b) == "" }); i >= 0 {
			return fmt.Errorf("%w: a push rule on %s names an empty branch", ErrBadTaskSpec, g.key())
		}
		if i := slices.IndexFunc(r.Paths, func(p string) bool { return !pathGlob(p) }); i >= 0 {
			return fmt.Errorf("%w: a push rule on %s has path %q, which must be a path from the repository's root, where * is text within one segment and ** alone is any segments", ErrBadTaskSpec, g.key(), r.Paths[i])
		}
	}
	return nil
}

// pathGlob is true for a path from a repository's root whose only special characters are *, and ** alone in a segment.
func pathGlob(p string) bool {
	if p == "" || strings.ContainsAny(p, "?[]{}\\") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || (strings.Contains(seg, "**") && seg != "**") {
			return false
		}
	}
	return true
}

// PushRepos are the repositories besides its own that the task's grants give push on.
func (t Task) PushRepos() []Repo {
	var out []Repo
	for _, r := range t.Repos {
		if !sameRepo(r.Repo, t.Repo) && slices.Contains(r.Actions, ForgePush) {
			out = append(out, r.Repo)
		}
	}
	return out
}

// ForgeRefusal is the four lines a call of a task to repo meets when Task.Access gives it nothing there and the forge
// asks for a credential. spec is Task.SpecRef of the task: a task's own spec, or none from a portal that names none,
// reads as this task's spec, which its agent proposes a change to. byReadList is Task.ReadListReaches of repo: then the
// repository settings' read list is the narrowest way to read it, and the lines lead with it and name the task's
// permissions.forge second, for push. Otherwise only permissions.forge gives access, and the lines name it alone.
func ForgeRefusal(repo Repo, spec SpecName, action, target string, byReadList bool) string {
	key := string(repo.Path)
	if repo.Host != DefaultRepoHost {
		key = repo.String()
	}
	who, last := proposal(spec)
	head := "moor refused " + action + " " + target + "\n"
	tail := " List every refusal in this task: the refused tool\n"
	if byReadList {
		return head +
			"repository " + repo.String() + ": neither the repository settings nor " + who + " give GitHub access on " + string(repo.Path) + ", so it cannot read " + string(repo.Path) + "\n" +
			"Narrowest line: read: [" + repo.String() + "] in the repository settings\n" +
			"Propose it with the propose tool: call it with no arguments to read the repository settings, then again with why, target repo_spec and edits that set read to its whole new list. " +
			"For push on " + string(repo.Path) + ", propose permissions.forge: {" + key + ": [read, push]} with target task_spec instead." + tail
	}
	return head +
		"repository " + repo.String() + ": " + who + " gives no GitHub access on " + string(repo.Path) + ", so it cannot read " + string(repo.Path) + "\n" +
		"Narrowest line: permissions.forge: {" + key + ": [read]}\n" +
		last + tail
}

// proposal is how a refusal names the task's spec, Task.SpecRef, and says how to propose its narrowest line: a task's
// own spec, or none from a portal that names none, reads as this task's spec.
func proposal(spec SpecName) (who, last string) {
	if spec == "" || strings.HasPrefix(string(spec), OwnSpecDir) || strings.HasPrefix(string(spec), BoxSpecDir) {
		return "this task", "Propose that line as a change to this task's stored prompt with the propose tool: call it with no arguments to read the stored prompt, then again with why, target task_spec and edits that set that line's key to its whole new value."
	}
	return "the saved task " + string(spec), "Propose it with the propose tool: call it with no arguments to read the saved task, then again with why, target task_spec and edits that set that line's key to its whole new value."
}

// ForgeRefusalIn finds the four lines of a forge refusal in a client's output, where git puts "remote: " before each,
// and gives them without it, joined by newlines.
func ForgeRefusalIn(text string) (string, bool) {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimPrefix(strings.TrimSpace(l), "remote: ")
		if len(out) == 0 && !strings.HasPrefix(l, "moor refused ") {
			continue
		}
		if out = append(out, l); len(out) == 4 {
			return strings.Join(out, "\n"), true
		}
	}
	return "", false
}

// Ungranted names the forge credentials a task's proxy adds only for a repository in Granted, and the task's spec,
// Task.SpecRef, that would grant another. The zero value withholds nothing.
type Ungranted struct {
	Spec SpecName
	// Box is the name of the held Box whose lines Spec is, for a refusal to tell its maker which Box to allow on.
	Box         BoxName
	Credentials []string
	Granted     []Repo
}

// Withholds is true for a forge credential on a call to repo, which the task's actions there do not grant.
func (u Ungranted) Withholds(credential string, repo Repo) bool {
	return credential != "" && slices.Contains(u.Credentials, credential) && !slices.ContainsFunc(u.Granted, func(r Repo) bool { return sameRepo(r, repo) })
}

// FetchesWithCredentials is true when the proxy of the policy sends a git fetch of repo with its forge credentials:
// repo is in the read set and Withholds keeps none of them from it. Any other repository is read only where the forge
// asks no credential, as a public one, which nothing tells before the fetch.
func (p Policy) FetchesWithCredentials(repo Repo) bool {
	if !slices.ContainsFunc(p.Allowed, func(r Repo) bool { return sameRepo(r, repo) }) {
		return false
	}
	return !slices.ContainsFunc(p.Ungranted.Credentials, func(c string) bool { return p.Ungranted.Withholds(c, repo) })
}
