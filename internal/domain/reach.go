package domain

import (
	"time"
)

// RepoAccess is a repository a person reaches through the app, and whether they may push to it.
type RepoAccess struct {
	Repo Repo
	Push bool
}

// Reach is a person's set as last read, when, a later failed read, and whether an installation changed since.
type Reach struct {
	Repos     []RepoAccess
	FetchedAt time.Time
	FailedAt  time.Time
	Outdated  bool
}

const (
	// ReachFresh is how long a read set, or a failed read, holds before the next request reads again.
	ReachFresh = 10 * time.Minute
	// ReachStartLimit is the age of the set past which nobody starts a task on it.
	ReachStartLimit = time.Hour
)

func (r Reach) Due(now time.Time) bool {
	last := r.FetchedAt
	if r.FailedAt.After(last) {
		last = r.FailedAt
	}
	return r.Outdated || now.Sub(last) >= ReachFresh
}

// Sight is what one request may see and change; every task query, stream and page reads it. The zero Sight sees all.
type Sight struct {
	limited bool
	push    map[Repo]bool
	forge   string
	asOf    time.Time
	failed  bool
	stale   bool
}

// SightOf is what a person with reach r sees at now. forge names their forge in the line shown when it did not answer.
func SightOf(r Reach, forge string, now time.Time) Sight {
	s := Sight{limited: true, push: make(map[Repo]bool, len(r.Repos)), forge: forge, asOf: r.FetchedAt}
	for _, a := range r.Repos {
		s.push[a.Repo] = a.Push
	}
	s.failed = r.FailedAt.After(r.FetchedAt)
	s.stale = now.Sub(r.FetchedAt) >= ReachStartLimit
	return s
}

func (s Sight) Limited() bool { return s.limited }

func (s Sight) Sees(repo Repo) bool {
	_, ok := s.push[repo]
	return !s.limited || ok
}

// Within lists the repositories s sees, and all is true when it sees every one.
func (s Sight) Within() (repos []Repo, all bool) {
	if !s.limited {
		return nil, true
	}
	repos = make([]Repo, 0, len(s.push))
	for r := range s.push {
		repos = append(repos, r)
	}
	return repos, false
}

// Refusal says why the person may not change a task of repo (steer, cancel, end, decide), or nothing when they may.
func (s Sight) Refusal(repo Repo) string {
	switch push, seen := s.push[repo]; {
	case !s.limited || push:
		return ""
	case !seen:
		return string(repo.Path) + " is not among the repositories you reach through the app."
	}
	return "You can read " + string(repo.Path) + " but not push to it, so you cannot start tasks on it."
}

// StartRefusal is Refusal for a new task (start, Run, Re-run, Build now), which also needs a set under an hour old.
func (s Sight) StartRefusal(repo Repo) string { return s.freshRefusal(repo, "you cannot start tasks") }

// freshRefusal is Refusal, and on a set over an hour old the sentence that stopped, what it stops, waits for the forge.
func (s Sight) freshRefusal(repo Repo, stopped string) string {
	if why := s.Refusal(repo); why != "" || !s.limited || !s.stale {
		return why
	}
	return s.forge + " has not answered since " + s.asOf.UTC().Format("15:04") + ", so " + stopped + " until it does."
}

// Note is the line about the set when the forge did not answer its last read.
func (s Sight) Note() string {
	if !s.failed {
		return ""
	}
	return s.forge + " did not answer. Your repositories as of " + s.asOf.UTC().Format("15:04") + "."
}

// CannotActError is a change the person's sight refuses, in a sentence they read.
type CannotActError struct{ Why string }

func (e *CannotActError) Error() string { return e.Why }
