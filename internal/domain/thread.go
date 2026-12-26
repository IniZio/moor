package domain

import (
	"errors"
	"strconv"
	"strings"
)

// Thread is the conversation of one pull request or issue, written host/owner/name#number in lower case. A
// repository's pull requests and issues share their numbers, so one key names either. A task a mention started holds
// its thread, and no second task can.
type Thread string

// ThreadOf is the thread of the pull request or issue numbered number on repo.
func ThreadOf(repo Repo, number int) Thread {
	return Thread(strings.ToLower(repo.String()) + "#" + strconv.Itoa(number))
}

// Thread is the thread the comment was written in.
func (c Comment) Thread() Thread { return ThreadOf(c.Repo, c.Number) }

// ErrThreadTaken refuses a start on a thread that another task holds.
var ErrThreadTaken = errors.New("another task holds the thread")

// PullHead is what a pull request's head is, for a task a mention starts on it: the ref and commit to check out, whether
// the head lives on a fork, and whether the pull request's author may write to the repository.
type PullHead struct {
	Ref          string
	Commit       Commit
	Fork         bool
	AuthorWrites bool
}

// Checkout is what a task a writer's mention started on the pull request checks out: its head, or, for a fork pull
// request whose author cannot write, the default branch, as empty ref and commit say. A writer asking does not make the
// fork's code run; the task reads the diff through GitHub.
func (h PullHead) Checkout() (string, Commit) {
	if h.Fork && !h.AuthorWrites {
		return "", ""
	}
	return h.Ref, h.Commit
}
