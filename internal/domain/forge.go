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
)

// AreaAccess is the level a forge token asks for one area: none, read or write, which order as their text does.
type AreaAccess string

const (
	AccessRead  AreaAccess = "read"
	AccessWrite AreaAccess = "write"
)

// ForgeScope is what a task's forge token asks, by area. The zero scope asks nothing: the task gets no token.
type ForgeScope struct {
	Contents     AreaAccess
	PullRequests AreaAccess
}

// actionScopes are the token areas each action needs. Any action reads; push writes contents, and the pull request
// actions write pull requests, since a comment on a pull request takes pull_requests: write.
var actionScopes = map[ForgeAction]ForgeScope{
	ForgeRead:        {Contents: AccessRead, PullRequests: AccessRead},
	ForgePush:        {Contents: AccessWrite, PullRequests: AccessRead},
	ForgePullRequest: {Contents: AccessRead, PullRequests: AccessWrite},
	ForgeComment:     {Contents: AccessRead, PullRequests: AccessWrite},
	ForgeReview:      {Contents: AccessRead, PullRequests: AccessWrite},
	ForgeLabel:       {Contents: AccessRead, PullRequests: AccessWrite},
}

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
		got := actionScopes[a]
		s.Contents, s.PullRequests = max(s.Contents, got.Contents), max(s.PullRequests, got.PullRequests)
	}
	return s
}

// None is true for the scope that asks nothing.
func (s ForgeScope) None() bool { return s == ForgeScope{} }

// ReadOnly is the scope with every area it asks at read level.
func (s ForgeScope) ReadOnly() ForgeScope {
	down := func(a AreaAccess) AreaAccess {
		if a == AccessWrite {
			return AccessRead
		}
		return a
	}
	return ForgeScope{Contents: down(s.Contents), PullRequests: down(s.PullRequests)}
}

// String names the areas the scope asks, as a person reads them: "contents: write and pull requests: read".
func (s ForgeScope) String() string {
	var parts []string
	if s.Contents != "" {
		parts = append(parts, "contents: "+string(s.Contents))
	}
	if s.PullRequests != "" {
		parts = append(parts, "pull requests: "+string(s.PullRequests))
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, " and ")
}

// ForgeGrant is one entry of a task spec's permissions.forge: the actions it grants on Repo, or with Here, the "." key,
// on the repository the run was started on.
type ForgeGrant struct {
	Here    bool
	Repo    Repo
	Actions []ForgeAction
	// DefaultPaths are the spec's permissions.push_default globs on the repository: a push may fast-forward its
	// default branch when every path it changes matches one. None leaves the default branch closed.
	DefaultPaths []string
}

// TaskRepo is one repository a task reaches on its forge and the actions granted there, none for a started repository
// its grants leave out.
type TaskRepo struct {
	Repo    Repo
	Actions []ForgeAction
	// DefaultPaths are the push_default globs granted on Repo, none for its default branch closed.
	DefaultPaths []string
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
		out[i].Actions = union(out[i].Actions, g.Actions)
		out[i].DefaultPaths = union(out[i].DefaultPaths, g.DefaultPaths)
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
		g := ForgeGrant{Repo: r.Repo, Actions: slices.Clone(r.Actions), DefaultPaths: slices.Clone(r.DefaultPaths)}
		if sameRepo(r.Repo, started) {
			g = ForgeGrant{Here: true, Actions: g.Actions, DefaultPaths: g.DefaultPaths}
		}
		out = append(out, g)
	}
	return out
}

// GrantChange is how the forge actions a task holds on one repository move under new grants.
type GrantChange struct {
	Repo           Repo
	Added, Removed []ForgeAction
	// AddedPaths and RemovedPaths are how the push_default globs on Repo move.
	AddedPaths, RemovedPaths []string
}

func (c GrantChange) moves() bool {
	return len(c.Added)+len(c.Removed)+len(c.AddedPaths)+len(c.RemovedPaths) > 0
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
		was, wasPaths := t.Grant(r.Repo), t.defaultPaths(r.Repo)
		c := GrantChange{
			Repo: r.Repo, Added: without(r.Actions, was), Removed: without(was, r.Actions),
			AddedPaths: without(r.DefaultPaths, wasPaths), RemovedPaths: without(wasPaths, r.DefaultPaths),
		}
		if c.moves() {
			out = append(out, c)
		}
	}
	for _, r := range t.Repos {
		if len(r.Actions)+len(r.DefaultPaths) > 0 && !slices.ContainsFunc(next, func(n TaskRepo) bool { return sameRepo(n.Repo, r.Repo) }) {
			out = append(out, GrantChange{Repo: r.Repo, Removed: slices.Clone(r.Actions), RemovedPaths: slices.Clone(r.DefaultPaths)})
		}
	}
	return next, out, nil
}

// AccessLines says each change in plain words, a line each, as "Adds read on example-org/docs-site", then the lines of
// hosts, or that there is none.
func AccessLines(changes []GrantChange, hosts []string) []string {
	var out []string
	for _, c := range changes {
		if len(c.Added) > 0 {
			out = append(out, "Adds "+actionList(c.Added)+" on "+shownRepo(c.Repo))
		}
		if len(c.Removed) > 0 {
			out = append(out, "Removes "+actionList(c.Removed)+" on "+shownRepo(c.Repo))
		}
		if len(c.AddedPaths) > 0 {
			out = append(out, "Adds default branch push of "+strings.Join(c.AddedPaths, ", ")+" on "+shownRepo(c.Repo))
		}
		if len(c.RemovedPaths) > 0 {
			out = append(out, "Removes default branch push of "+strings.Join(c.RemovedPaths, ", ")+" on "+shownRepo(c.Repo))
		}
	}
	out = append(out, hosts...)
	if len(out) == 0 {
		return []string{"No change to access."}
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
	for _, c := range changes {
		if len(c.Added)+len(c.AddedPaths) == 0 {
			continue
		}
		if why := s.StartRefusal(c.Repo); why != "" {
			granted := "default branch push of " + strings.Join(c.AddedPaths, ", ")
			if len(c.Added) > 0 {
				granted = actionList(c.Added)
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

// shownRepo is how a person reads repo: owner/name on the default forge, else with its host.
func shownRepo(repo Repo) string {
	if repo.Host != DefaultRepoHost {
		return repo.String()
	}
	return string(repo.Path)
}

// Grant is the actions the task may do on repo, none for a repository it was not granted.
func (t Task) Grant(repo Repo) []ForgeAction {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].Actions
	}
	return nil
}

func (t Task) defaultPaths(repo Repo) []string {
	if i := slices.IndexFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) }); i >= 0 {
		return t.Repos[i].DefaultPaths
	}
	return nil
}

// DefaultPushes are the task's push_default grants, which its Box proxy lets fast-forward a default branch.
func (t Task) DefaultPushes() []DefaultPush {
	var out []DefaultPush
	for _, r := range t.Repos {
		if len(r.DefaultPaths) > 0 {
			out = append(out, DefaultPush{Repo: r.Repo, Paths: slices.Clone(r.DefaultPaths)})
		}
	}
	return out
}

// validate refuses bad actions, push_default globs on a repository the grant gives no push, and a bad glob.
func (g ForgeGrant) validate() error {
	if err := ValidateForge(g.Actions); err != nil {
		return fmt.Errorf("forge %s: %w", g.key(), err)
	}
	if len(g.DefaultPaths) > 0 && !slices.Contains(g.Actions, ForgePush) {
		return fmt.Errorf("%w: push_default %s needs push in permissions.forge %s", ErrBadTaskSpec, g.key(), g.key())
	}
	if i := slices.IndexFunc(g.DefaultPaths, func(p string) bool { return !pathGlob(p) }); i >= 0 {
		return fmt.Errorf("%w: push_default %s path %q must be a path from the repository's root, where * is text within one segment and ** alone is any segments", ErrBadTaskSpec, g.key(), g.DefaultPaths[i])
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

// GrantedIn lists the repositories the task's forge credentials reach: each with an action granted, and every member
// of reads when its own repository has one.
func (t Task) GrantedIn(reads ReadSet) []Repo {
	if len(t.Grant(t.Repo)) > 0 {
		return reads.Repos()
	}
	var out []Repo
	for _, r := range t.Repos {
		if len(r.Actions) > 0 {
			out = append(out, r.Repo)
		}
	}
	return out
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

// ForgeScope is what the task's forge token for repo asks: what its actions there need, nothing when it has none, and
// for a task a Try measures the same areas to read.
func (t Task) ForgeScope(repo Repo) ForgeScope {
	s := ScopeOf(t.Grant(repo))
	if t.Measured() {
		return s.ReadOnly()
	}
	return s
}

// ForgeRefusal is the four lines a call of a task to repo meets when the task's forge actions there grant nothing and
// the forge asks for a credential. spec is Task.SpecRef of the task: a task's own spec, or none from a portal that names
// none, reads as this task's spec, which its agent proposes a change to. A saved spec's task keeps the line it had
// before: its proposal is refused until saved specs are kept in moor, and then changes later runs only.
func ForgeRefusal(repo Repo, spec SpecName, action, target string) string {
	key := string(repo.Path)
	if repo.Host != DefaultRepoHost {
		key = repo.String()
	}
	who, last := proposal(spec)
	return "moor refused " + action + " " + target + "\n" +
		"forge " + repo.String() + ": " + who + " declares no forge permissions on " + string(repo.Path) + ", so it cannot read " + string(repo.Path) + "\n" +
		"Narrowest line: task spec permissions.forge: {" + key + ": [read]}\n" +
		last + " List every refusal in this task: the refused tool\n"
}

// proposal is how a refusal names the task's spec, Task.SpecRef, and says how to propose its narrowest line: a task's
// own spec, or none from a portal that names none, reads as this task's spec.
func proposal(spec SpecName) (who, last string) {
	if spec == "" || strings.HasPrefix(string(spec), OwnSpecDir) {
		return "this task's spec", "Propose that line as a change to this task's spec with the propose tool: call it with no arguments to read the spec, then again with why, target task_spec and edits that set that line's key to its whole new value."
	}
	return "task spec " + string(spec), "Propose it with the propose tool: call it with no arguments to read the spec, then again with why, target task_spec and edits that set that line's key to its whole new value."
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
	Spec        SpecName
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
