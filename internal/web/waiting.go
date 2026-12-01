package web

import (
	"context"
	"html"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// waitView says what a waiting task waits for. Head is the bold line of the wait box on Summary and More the sentence
// under it, which ends with the tasks holding the slots, linked. Text is both as one line, for the JSON.
type waitView struct {
	Kind  domain.WaitKind
	Text  string
	Tasks []string
	Head  string
	More  string
}

// waitShort is the reason as the row tail and the tag beside the run title say it.
var waitShort = map[domain.WaitKind]string{
	domain.WaitNoMachine:  "waiting for a machine",
	domain.WaitDraining:   "waiting for a machine",
	domain.WaitSlotsTaken: "waiting for a free slot",
	domain.WaitUpdating:   "waiting for machines to update",
	domain.WaitModelLimit: "waiting for the usage limit",
}

func waitOf(kind domain.WaitKind, head, more string) *waitView {
	return &waitView{Kind: kind, Head: head, More: more, Text: head + " " + more}
}

// waitViewOf words w, or gives nil when nothing holds the task back. Machines are the rows w names by id.
func waitViewOf(w domain.Wait, ms ...domain.Machine) *waitView {
	switch w.Kind {
	case domain.WaitNoMachine:
		return waitOf(w.Kind, "Waiting for a machine.", "No machine is linked.")
	case domain.WaitDraining:
		return waitOf(w.Kind, "Waiting for a machine.", "Every machine is draining and takes no new tasks.")
	case domain.WaitSlotsTaken:
		if len(w.Holders) == 0 {
			return waitOf(w.Kind, "Waiting for a free slot.", "Every machine's slots are taken.")
		}
		v := waitOf(w.Kind, "Waiting for a free slot.", "Every machine's slots are taken by")
		for _, id := range w.Holders {
			v.Tasks = append(v.Tasks, string(id))
		}
		return v
	case domain.WaitUpdating:
		return waitOf(w.Kind, "Waiting for a machine to finish updating.", updatingText(w, ms))
	case domain.WaitModelLimit:
	}
	return nil
}

// updatingText names each machine an update holds and each that is full. A machine refuses starts only while it waits
// for the starts in flight and restarts, so the task goes on when that ends, on the new build or the old one.
func updatingText(w domain.Wait, ms []domain.Machine) string {
	byID := map[domain.RunnerID]domain.Machine{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	var b strings.Builder
	for _, id := range w.Machines {
		m := byID[id]
		b.WriteString(displayName(domain.Machine{ID: id, Name: m.Name}) + " is updating to " + m.Update.Build + ". ")
	}
	for _, id := range w.Busy {
		b.WriteString(displayName(domain.Machine{ID: id, Name: byID[id].Name}) + " is full. ")
	}
	if len(w.Busy) == 0 && len(w.Machines) == 1 {
		b.WriteString("This task starts once it restarts or keeps its build.")
	} else {
		b.WriteString("This task starts on the first machine free.")
	}
	return b.String()
}

// waitLine draws More with a link on each task. It writes the markup itself, since a template puts a space around
// every expression, which would split a task from the comma after it.
func waitLine(v waitView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(html.EscapeString(v.More))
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

// waitsFor says what a task that has not started waits for. A starting task can wait too: its machine refuses the
// start while it updates. A machine table that cannot be read leaves the line out.
func (s *server) waitsFor(ctx context.Context, t domain.Task) *waitView {
	if v := s.limitWait(ctx, t); v != nil {
		return v
	}
	if !unstarted(t) {
		return nil
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return nil
	}
	if w := domain.UpdateWait(ms, s.now(), t.Runner); w.Kind != "" {
		return waitViewOf(w, ms...)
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

func waitTag(v *waitView) string {
	if v == nil {
		return ""
	}
	return waitShort[v.Kind]
}

// markWaits puts the short reason in the tail of each row whose task waits, from one read of the machines.
func (s *server) markWaits(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	if !slices.ContainsFunc(items, func(it domain.TaskListing) bool { return unstarted(it.Task) }) {
		return
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return
	}
	for i, it := range items {
		if unstarted(it.Task) {
			rows[i].Wait = waitShort[rowWait(it.Task, ms, s.now())]
		}
	}
}

// unstarted is a task that can wait: one not yet placed, or one whose machine has not yet started it.
func unstarted(t domain.Task) bool { return t.State == domain.Waiting || t.State == domain.Starting }

func rowWait(t domain.Task, ms []domain.Machine, now time.Time) domain.WaitKind {
	if w := domain.UpdateWait(ms, now, t.Runner); w.Kind != "" || t.State != domain.Waiting {
		return w.Kind
	}
	return domain.WaitOf(ms, now).Kind
}
