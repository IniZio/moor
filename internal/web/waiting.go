package web

import (
	"context"
	"html"
	"io"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// waitView is the one line that says what a waiting task waits for. Tasks are the ones holding the slots, which the
// page links, and the line ends with them and a full stop.
// Head and More are the bold line and the sentence of the wait box on Summary.
type waitView struct {
	Kind  domain.WaitKind
	Text  string
	Tasks []string
	Head  string
	More  string
}

// waitViewOf words w, or gives nil when nothing holds the task back.
func waitViewOf(w domain.Wait) *waitView {
	switch w.Kind {
	case domain.WaitNoMachine:
		return &waitView{Kind: w.Kind, Text: "Waiting for a machine. No machine is linked."}
	case domain.WaitDraining:
		return &waitView{Kind: w.Kind, Text: "Waiting for a machine. Every machine is draining and takes no new tasks."}
	case domain.WaitSlotsTaken:
		v := &waitView{Kind: w.Kind, Text: "Waiting for a free slot. Every machine's slots are taken."}
		if len(w.Holders) > 0 {
			v.Text = "Waiting for a free slot. Every machine's slots are taken by"
			for _, id := range w.Holders {
				v.Tasks = append(v.Tasks, string(id))
			}
		}
		return v
	case domain.WaitUpdating, domain.WaitModelLimit:
	}
	return nil
}

// waitLine draws the line with a link on each task. It writes the markup itself, since a template puts a space
// around every expression, which would split a task from the comma after it.
func waitLine(v waitView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(html.EscapeString(v.Text))
		for i, id := range v.Tasks {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(" ")
			b.WriteString(`<a class="lnk" href="/tasks/` + url.PathEscape(id) + `">#` + html.EscapeString(id) + "</a>")
		}
		if len(v.Tasks) > 0 {
			b.WriteString(".")
		}
		_, err := io.WriteString(w, b.String())
		return err //nolint:wrapcheck // the writer's own error
	})
}

// Line is the view as one plain line, for the JSON.
func (v waitView) Line() string {
	if len(v.Tasks) == 0 {
		return v.Text
	}
	ids := make([]string, len(v.Tasks))
	for i, id := range v.Tasks {
		ids[i] = "#" + id
	}
	return v.Text + " " + strings.Join(ids, ", ") + "."
}

// waitsFor says what a waiting task waits for. A machine table that cannot be read leaves the line out.
func (s *server) waitsFor(ctx context.Context, t domain.Task) *waitView {
	if v := s.limitWait(ctx, t); v != nil {
		return v
	}
	if t.State != domain.Waiting {
		return nil
	}
	w, err := s.deps.Machines.WaitingFor(ctx)
	if err != nil {
		return nil
	}
	return waitViewOf(w)
}

func waitTag(_ *waitView) string { return "" }

func (s *server) markWaits(_ context.Context, _ []domain.TaskListing, _ []rowView) {}
