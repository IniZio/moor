package web

import (
	"context"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// askState is where an ask stands on the Run page: open while it waits, then answered, superseded by a relaunch, or
// left unanswered when the task ended first.
type askState string

const (
	askOpen       askState = "open"
	askAnswered   askState = "answered"
	askSuperseded askState = "superseded"
	askUnanswered askState = "unanswered"
	// askProposed is a proposed home change, which no one answers: a person merges or drops its pull request.
	askProposed askState = "proposed"
	// askRevert is a held-out revert waiting for a person to merge or drop its branch.
	askRevert askState = "revert"
)

type askView struct {
	ID      string
	Text    string
	Options []string
	At      string
	// Until is when an open ask expires, and is empty when nothing ends the wait.
	Until string
	State askState
	// Short is the question up to its first question mark, for the history line; Note says how it ended.
	Short          string
	Note           string
	Change, Branch string
	// To is who the ask reaches, empty when the portal keeps no levels.
	To string
}

func asksOf(t domain.Task, list []domain.Ask, names personNames) []askView {
	out := make([]askView, 0, len(list))
	for _, a := range list {
		v := askView{ID: strconv.FormatInt(a.ID, 10), Text: a.Text, Options: a.Options, At: hhmm(a.Created), Short: shortAsk(a.Text)}
		switch {
		case a.Revert() && !a.Answered:
			v.State, v.Branch = askRevert, a.Branch
		case a.Kind == domain.AskPropose && !a.Revert():
			v.State, v.Change, v.Branch = askProposed, a.Change, a.Branch
		case a.Answered:
			v.State, v.Note = askAnswered, a.Answer+" · "+answeredBy(a.By, names)
		case a.Superseded:
			v.State, v.Note = askSuperseded, "superseded: the agent was relaunched"
		case t.State == domain.Unanswered:
			v.State, v.Note = askUnanswered, "nobody answered in time"
		case t.Ended():
			v.State, v.Note = askUnanswered, "unanswered: the task ended"
		default:
			v.State = askOpen
			if !t.Deadline.IsZero() {
				v.Until = "open until " + when(t.Deadline)
			}
		}
		out = append(out, v)
	}
	return out
}

func answeredBy(p domain.Person, names personNames) string {
	if p == terminalPerson {
		return "typed in the terminal"
	}
	return names.of(p)
}

// changeName names a proposal's pull request by its number, or by its link when that has none.
func changeName(link string) string {
	if _, n, ok := strings.Cut(link, "/pull/"); ok && n != "" {
		return "pull request #" + n
	}
	return link
}

func shortAsk(text string) string { return domain.FirstQuestion(text) }

// asks lists a task's asks for its Run page, none when the portal keeps no asks or cannot read them now.
func (s *server) asks(ctx context.Context, t domain.Task) []askView {
	if s.deps.Asks == nil {
		return nil
	}
	list, err := s.deps.Asks.List(ctx, t.ID)
	if err != nil {
		return nil
	}
	var by []domain.Person
	for _, a := range list {
		by = append(by, a.By)
	}
	views := asksOf(t, list, s.namesOf(ctx, by...))
	if s.deps.Notify == nil {
		return views
	}
	aud, names, err := s.audience(ctx, []domain.Person{t.StartedBy})
	if err != nil {
		return views
	}
	for i, a := range list {
		if views[i].State == askOpen || views[i].State == askProposed || views[i].State == askRevert {
			views[i].To = toLine(aud.AskTo(t, a), t, names)
		}
	}
	return views
}
