package web

import (
	"context"
	"log/slog"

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

// glyph is the step glyph of a row: the check mark once done, the dot while open.
func (n namedRow) glyph() string {
	if n.Done {
		return "done"
	}
	return "now"
}

func namedRowsOf(all []domain.NamedTask) []namedRow {
	var out []namedRow
	for _, n := range all {
		row := namedRow{Number: n.Number, Title: n.Title, State: "Open", Done: n.Done()}
		if n.Done() {
			row.State, row.Result, row.Href = "Done", n.Result, n.Link()
		}
		out = append(out, row)
	}
	return out
}

// markNamed puts on the page of a thread's task the tasks its agent named. Any other task, and a thread whose names cannot
// be read, shows none.
func (s *server) markNamed(ctx context.Context, v *runView, t domain.Task) {
	if s.deps.NamedList == nil || !t.InThread {
		return
	}
	all, err := s.deps.NamedList.NamedTasks(ctx, t.ID)
	if err != nil {
		slog.WarnContext(ctx, "read the named tasks of a task for its page", "task", t.ID, "err", err)
		return
	}
	v.Named = namedRowsOf(all)
}
