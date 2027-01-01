package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ParksAtTurnEnd tells a thread whose agent named work and finished all of it, so its idle wait gives up the slot at once.
func ParksAtTurnEnd(session Task, named []NamedTask) bool {
	return session.InThread && len(named) > 0 && !slices.ContainsFunc(named, func(n NamedTask) bool { return !n.Done() })
}

// ErrBadNamedTask says a naming has no title or a finish has no result.
var ErrBadNamedTask = errors.New("bad named task")

// NamedTask is a task the agent names inside its session. The ask grows as the agent names the same number again, and the
// task is open until the agent finishes it with a result line.
type NamedTask struct {
	Session TaskID
	Number  int // within the session, from 1
	Title   string
	Ask     string
	NamedAt time.Time
	DoneAt  time.Time
	Result  string
	Output  string
}

// ShownNamed is the named task a thread's status shows: the newest open one, and when every one is done the one finished
// last. The second result is false when the thread has none.
func ShownNamed(all []NamedTask) (NamedTask, bool) {
	var shown NamedTask
	found := false
	for _, n := range all {
		switch {
		case !found, n.Done() == shown.Done() && n.newer(shown), shown.Done() && !n.Done():
			shown, found = n, true
		}
	}
	return shown, found
}

// newer tells whether n comes after o among tasks alike in being open or done: the higher number while open, the later
// finish while done, the higher number between tasks finished together.
func (n NamedTask) newer(o NamedTask) bool {
	if n.Done() && !n.DoneAt.Equal(o.DoneAt) {
		return n.DoneAt.After(o.DoneAt)
	}
	return n.Number > o.Number
}

// Link is where the delivered work is when that is a web address, and empty when the agent gave none or gave something else.
func (n NamedTask) Link() string {
	_, host, ok := strings.Cut(n.Output, "://")
	if !ok || host == "" || (!strings.HasPrefix(n.Output, "https://") && !strings.HasPrefix(n.Output, "http://")) || strings.ContainsAny(n.Output, "<>| \t\r\n") {
		return ""
	}
	return n.Output
}

// Done tells whether the task is finished.
func (n NamedTask) Done() bool { return !n.DoneAt.IsZero() }

// Named is n after the agent names it with title and ask at at. n is the row as stored, zero for a new one.
func (n NamedTask) Named(title, ask string, at time.Time) (NamedTask, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return n, fmt.Errorf("a task needs a title: %w", ErrBadNamedTask)
	}
	n.Title, n.Ask = title, strings.TrimSpace(ask)
	if n.NamedAt.IsZero() {
		n.NamedAt = at
	}
	n.DoneAt, n.Result, n.Output = time.Time{}, "", ""
	return n, nil
}

// Finished is n after the agent finishes it with result and output at at.
func (n NamedTask) Finished(result, output string, at time.Time) (NamedTask, error) {
	result = strings.TrimSpace(result)
	if result == "" {
		return n, fmt.Errorf("a done task needs a result line: %w", ErrBadNamedTask)
	}
	if n.DoneAt.IsZero() {
		n.DoneAt = at
	}
	n.Result, n.Output = result, strings.TrimSpace(output)
	return n, nil
}
