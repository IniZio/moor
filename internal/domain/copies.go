package domain

import (
	"slices"
	"strings"
	"time"
)

// Copy is one repository that the arm of a Try holds its own copy of, as the task's proxy is told of it: where the copy
// starts and what the task may do there.
type Copy struct {
	Repo Repo
	// Ref is the ref the copy starts at, empty for the repository's default branch.
	Ref string
	// Commit is the commit the Try pinned there, empty when it pinned none.
	Commit Commit
	// PullRequests is the access the task's permissions give on pull requests there, as a real run's token would carry it.
	PullRequests AreaAccess
}

// CopyOpened is what a proxy reports of a copy it opened: how long it took and how large the copy was.
type CopyOpened struct {
	Took  time.Duration
	Bytes int64
}

// The words a copy-ready note's text starts with and puts between the repository and the time, which Note writes and
// IsCopyReadyNote reads.
const (
	copyNoteStart = "copy of "
	copyNoteReady = " ready in "
)

// Note is the text of the note that says the copy of repo is ready, such as "copy of acme/shop ready in 41 s, 212 MB". It
// holds no phase and detail apart: the whole text is the note's phase.
func (o CopyOpened) Note(repo Repo) string {
	return copyNoteStart + shownRepo(repo) + copyNoteReady + gcDuration(o.Took.Seconds()) + ", " + gcBytes(o.Bytes)
}

// IsCopyReadyNote is true when text is what Note writes: it starts with the words, holds no ": " to make a phase of it, and
// has the ready words after the repository.
func IsCopyReadyNote(text string) bool {
	rest, ok := strings.CutPrefix(text, copyNoteStart)
	return ok && !strings.Contains(text, ": ") && strings.Contains(rest, copyNoteReady)
}

// Copies are the copies of GitHub that a Try measures the task on: its own repository first, then each other repository its
// row names. Only repositories on the default forge have one. A task that no Try measures has none.
func (t Task) Copies() []Copy {
	if !t.Measured() {
		return nil
	}
	var out []Copy
	if t.Repo.Host == DefaultRepoHost {
		out = append(out, Copy{Repo: t.Repo, Ref: t.Ref, Commit: t.Commit, PullRequests: ScopeOf(t.Grant(t.Repo)).PullRequests})
	}
	for _, r := range t.Repos {
		if r.Repo.Host != DefaultRepoHost || slices.ContainsFunc(out, func(c Copy) bool { return sameRepo(c.Repo, r.Repo) }) {
			continue
		}
		out = append(out, Copy{Repo: r.Repo, Commit: r.Commit, PullRequests: ScopeOf(r.Actions).PullRequests})
	}
	return out
}
