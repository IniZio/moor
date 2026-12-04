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
	return "", fmt.Errorf("%w: unknown forge action %q", ErrBadTaskSpec, s)
}

// ValidateForge refuses an unknown or repeated action, and pull_request without push, which has nothing to open from.
func ValidateForge(actions []ForgeAction) error {
	for i, a := range actions {
		if _, err := ParseForgeAction(string(a)); err != nil {
			return err
		}
		if slices.Contains(actions[:i], a) {
			return fmt.Errorf("%w: repeated forge action %q", ErrBadTaskSpec, a)
		}
	}
	if slices.Contains(actions, ForgePullRequest) && !slices.Contains(actions, ForgePush) {
		return fmt.Errorf("%w: forge action pull_request needs push, to have a branch to open from", ErrBadTaskSpec)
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

// ForgeScope is what the task's forge token asks. A free-prompt task reads its repository. A spec's task asks what its
// spec's forge actions need, nothing when it declares none, and a task a Try measures asks the same areas to read.
func (t Task) ForgeScope() ForgeScope {
	if t.Spec == nil {
		return ScopeOf([]ForgeAction{ForgeRead})
	}
	s := ScopeOf(t.Forge)
	if t.Measured() {
		return s.ReadOnly()
	}
	return s
}
