package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// NamedLister lists the tasks a thread's agent named, in number order.
type NamedLister interface {
	NamedTasks(ctx context.Context, session domain.TaskID) ([]domain.NamedTask, error)
}

// namedRow is a task the thread's agent named, drawn as one row: its number and title, open or done, and the line it
// delivered with where that is.
type namedRow struct {
	Number       int
	Title, State string
	Result, Href string
	Done         bool
}

func namedRowsOf(all []domain.NamedTask) []namedRow { return nil }

func (s *server) markNamed(ctx context.Context, v *runView, t domain.Task) {}
