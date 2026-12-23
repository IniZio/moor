package domain

import (
	"errors"
	"slices"
	"time"
)

// ErrShadowShrinks refuses a save of a measured task's shadow that would drop a branch, a pull request, a comment
// or a review the saved one has, as a proxy that seeded its shadow afresh and lost what the task made would.
var ErrShadowShrinks = errors.New("the save has less than the saved shadow")

// ShadowMade is what a task a Try measures made on its shadow forge: the branches it pushed and the pull requests it
// opened, none of which reached the forge.
type ShadowMade struct {
	Branches []ShadowBranch
	Pulls    []ShadowPull
}

// ShadowBranch is a branch a measured task pushed: its name, its commit and the subjects of the commits the task pushed
// there that the seed lacks, newest first. The default branch is a branch like any other.
type ShadowBranch struct {
	Name, SHA string
	Subjects  []string
}

// ShadowPull is a pull request a measured task opened on its shadow forge, with its head commit, its diff against its
// base and the comments and reviews it got there.
type ShadowPull struct {
	Number                             int
	Title, Head, Base, Body, Diff, SHA string
	Created                            time.Time
	Comments, Reviews                  []ShadowNote
}

// ShadowNote is a comment, or a review with its state, on a shadow pull request, by its number on the shadow.
type ShadowNote struct {
	ID          int64
	Body, State string
	At          time.Time
}

// ShadowSaved is what a measured task's proxy saves of its shadow forge, so a proxy recreated mid-task can seed the
// shadow with it: what the task made, and a git bundle of the objects of its branches and pull requests that the
// forge does not have.
type ShadowSaved struct {
	Made   ShadowMade
	Bundle []byte
}

// Pull is the pull request numbered n, false when the task opened none of that number.
func (m ShadowMade) Pull(n int) (ShadowPull, bool) {
	for _, p := range m.Pulls {
		if p.Number == n {
			return p, true
		}
	}
	return ShadowPull{}, false
}

// Empty is true when the task made nothing on its shadow.
func (m ShadowMade) Empty() bool { return len(m.Branches)+len(m.Pulls) == 0 }

// Covers is true when m has every branch and pull request old has, each pull request with at least as many comments
// and reviews.
func (m ShadowMade) Covers(old ShadowMade) bool {
	for _, b := range old.Branches {
		if !slices.ContainsFunc(m.Branches, func(n ShadowBranch) bool { return n.Name == b.Name }) {
			return false
		}
	}
	for _, o := range old.Pulls {
		p, ok := m.Pull(o.Number)
		if !ok || len(p.Comments) < len(o.Comments) || len(p.Reviews) < len(o.Reviews) {
			return false
		}
	}
	return true
}
