package domain

import (
	"errors"
	"time"
)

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

// Done tells whether the task is finished.
func (n NamedTask) Done() bool { return !n.DoneAt.IsZero() }

// Named is n after the agent names it with title and ask at at. n is the row as stored, zero for a new one.
func (n NamedTask) Named(title, ask string, at time.Time) (NamedTask, error) {
	return n, errors.New("not built")
}

// Finished is n after the agent finishes it with result and output at at.
func (n NamedTask) Finished(result, output string, at time.Time) (NamedTask, error) {
	return n, errors.New("not built")
}
