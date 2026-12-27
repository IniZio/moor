package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// ThreadKey is the key of the thread the comment was written in, on the surface source: the pull request or issue,
// written host/owner/name#number in lower case. A repository's pull requests and issues share their numbers, so one key
// names either.
func (c Comment) ThreadKey(source EventSource) ThreadKey {
	return ThreadKey{Surface: string(source), Ref: strings.ToLower(c.Repo.String()) + "#" + strconv.Itoa(c.Number)}
}

// WaitMark names the comment a mention that did not start waits on. It ends the delivery's stored outcome, and the
// delivery is found by it once the comment's writer connected their account or set their key.
func (c Comment) WaitMark() string {
	return fmt.Sprintf("(comment %d by %s user %d)", c.ID, c.Surface, c.AuthorID)
}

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
