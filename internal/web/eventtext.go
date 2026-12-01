package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// readEvent reads the event of a task with its source's adapter, for the words that a bare task row lacks: the
// pull request's title, its number and who opened it.
func (s *server) readEvent(t domain.Task) (domain.EventText, bool) {
	if t.Event == nil || s.deps.Events == nil {
		return domain.EventText{}, false
	}
	return s.deps.Events.Read(*t.Event)
}

// eventHow words how an event started a task, as the second line has it after the task number: who opened the
// pull request for a webhook, and who ran the spec for a Run.
func eventHow(t domain.Task, text domain.EventText, n personNames) string {
	_, byEvent := t.StartedBy.Event()
	switch {
	case byEvent && text.Verb != "" && text.Actor != "":
		return text.Subject + " " + text.Verb + " by " + text.Actor
	case byEvent:
		return text.Subject
	}
	if text.Subject == "" {
		return "Run by " + n.of(t.StartedBy)
	}
	return text.Subject + ", Run by " + n.of(t.StartedBy)
}

// rowFor draws a task's row with what its event's source reads of the event.
func (s *server) rowFor(it domain.TaskListing, n personNames) rowView {
	r := rowOf(it, s.now(), n)
	if text, ok := s.readEvent(it.Task); ok {
		r.Title = orText(text.Title, r.Title)
		r.Tail = "#" + string(it.Task.ID) + ": " + eventHow(it.Task, text, n)
		if it.ReplacedBy != "" {
			r.Tail += ", replaced by #" + string(it.ReplacedBy)
		}
	}
	return r
}

// jsonTaskRead is the task as the API lists it, titled by its event's source when it has one.
func (s *server) jsonTaskRead(it domain.TaskListing, n personNames) jsonTask {
	j := jsonTaskOf(it, n)
	if text, ok := s.readEvent(it.Task); ok {
		j.Title = orText(text.Title, j.Title)
	}
	return j
}

// run draws the Run page of a task, with the pull request words where the task has an event.
func (s *server) run(ctx context.Context, t domain.Task, rows []domain.EventRow) runView {
	n := s.namesOf(ctx, t.StartedBy)
	v := buildRunWith(t, rows, s.now(), runLinks{answer: s.answerLink(t), names: n})
	if t.Spec != nil {
		v.SpecURL = s.homeURL(t.Spec.File, t.HomeCommit)
	}
	text, ok := s.readEvent(t)
	if !ok {
		return v
	}
	v.Row = s.rowFor(domain.TaskListing{Task: t}, n)
	v.Subject = text.Subject
	v.Facts.Detail, v.Facts.DetailURL = text.Subject, safeURL(text.URL)
	_, byEvent := t.StartedBy.Event()
	if text.Starter != "" && byEvent {
		v.Facts.Started = "Started by " + text.Starter + " " + ago(s.now(), t.CreatedAt)
	}
	if byEvent && text.Verb != "" && text.Actor != "" {
		v.Facts.Detail = text.Actor + " " + text.Verb + " " + text.Subject
	}
	return v
}

// answerLink links the comment a delivery posted with what its event's source reads, and gives no link for a task
// that has no event or a source that cannot make one.
func (s *server) answerLink(t domain.Task) func(domain.DeliveredData) string {
	if t.Event == nil || s.deps.Events == nil {
		return nil
	}
	return func(d domain.DeliveredData) string {
		u, ok := s.deps.Events.AnswerURL(*t.Event, d)
		if !ok {
			return ""
		}
		return safeURL(u)
	}
}

func orText(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}
