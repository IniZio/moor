package web

import (
	"context"
	"log/slog"
	"strings"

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

func (s *server) authorLogin(t domain.Task) (string, bool) {
	if t.Event == nil || s.deps.Events == nil {
		return "", false
	}
	return s.deps.Events.Author(*t.Event)
}

// authorsOf maps each task to the person who wrote the pull request it ran for, among those who signed in here. A task
// whose event names no author, or whose author never signed in, has none.
func (s *server) authorsOf(ctx context.Context, tasks []domain.Task) map[domain.TaskID]domain.Person {
	out := map[domain.TaskID]domain.Person{}
	logins := map[domain.TaskID]string{}
	var all []string
	for _, t := range tasks {
		if login, ok := s.authorLogin(t); ok {
			logins[t.ID] = login
			all = append(all, login)
		}
	}
	if s.deps.People == nil || len(all) == 0 {
		return out
	}
	found, err := s.deps.People.ByLogin(ctx, all)
	if err != nil {
		slog.WarnContext(ctx, "read the authors of pull requests", "err", err)
	}
	for id, login := range logins {
		if p, ok := found[login]; ok {
			out[id] = p
		}
	}
	return out
}

// eventHow words who an event started a task for: who opened the pull request for a webhook, and the pull request a
// person ran a saved task on.
func eventHow(t domain.Task, text domain.EventText, n personNames) string {
	_, byEvent := t.StartedBy.Event()
	switch {
	case byEvent && text.Verb != "" && text.Actor != "":
		return text.Subject + " " + text.Verb + " by " + text.Actor
	case byEvent || text.Subject == "":
		return text.Subject
	}
	return text.Subject + ", " + n.label(t.StartedBy)
}

// rowFor draws a task's row with what its event's source reads of the event.
func (s *server) rowFor(it domain.TaskListing, n personNames) rowView {
	r := rowOf(it, s.now(), n)
	if text, ok := s.readEvent(it.Task); ok {
		r.Title = orText(text.Title, r.Title)
		r.Who = orText(eventHow(it.Task, text, n), r.Who)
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
	v := buildRunWith(t, rows, s.now(), runLinks{answer: s.answerLink(t), names: n, viewer: personOf(ctx), files: s.resultFiles(t.ID), public: s.public, home: s.deps.HomeRepo})
	v.Facts.Key = s.keyNote(ctx, t, n)
	switch {
	case t.Spec != nil && t.SpecVersion > 0 && strings.HasPrefix(t.Spec.File, domain.SavedSpecDir):
		v.SpecURL = savedTaskHref(t.Spec.File)
	case t.Spec != nil:
		v.SpecURL = s.homeURL(t.Spec.File, t.HomeCommit)
	}
	text, ok := s.readEvent(t)
	if !ok {
		return v
	}
	v.Row = s.rowFor(domain.TaskListing{Task: t}, n)
	v.wordEvent(t, text, n)
	v.Subject = text.Subject
	v.Facts.Detail, v.Facts.DetailURL = text.Subject, safeURL(text.URL)
	_, byEvent := t.StartedBy.Event()
	if text.Starter != "" && byEvent {
		v.Facts.By = text.Starter
	}
	if byEvent && text.Verb != "" && text.Actor != "" {
		v.Facts.Detail = text.Actor + " " + text.Verb + " " + text.Subject
	}
	return v
}

// wordEvent puts the event's own words on the source line of the thread and on the comment that was not posted. A run by
// hand whose source has no words keeps the line the thread gave it.
func (v *runView) wordEvent(t domain.Task, text domain.EventText, n personNames) {
	if first := v.Thread.Items; len(first) > 0 && first[0].Kind == itemSource {
		if how := eventHow(t, text, n); how != "" {
			first[0].Line = string(t.Spec.Name) + " · " + how
		}
	}
	if v.Answer != nil && v.Answer.At == "not posted" && strings.HasPrefix(strings.ToLower(text.Subject), "pull request") {
		v.Answer.Text = "Comment on " + strings.ToLower(text.Subject[:1]) + text.Subject[1:]
	}
}

// answerLink links the comment a delivery posted with what its event's source reads, and gives no link for a task
// that has no event or a source that cannot make one.
// resultFiles gives the signed address of a file of a version of the task.
func (s *server) resultFiles(id domain.TaskID) func(int, string) string {
	if s.deps.Results == nil {
		return nil
	}
	return func(n int, p string) string { return s.signedFile(id, n, p) }
}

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
