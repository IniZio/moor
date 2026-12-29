package web

import (
	"context"
	"log/slog"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// ScreenLog keeps each change of hands on a task's screen as a row of the task, kind domain.KindScreenTaken or
// domain.KindScreenReturned.
type ScreenLog interface {
	RecordScreen(ctx context.Context, id domain.TaskID, kind domain.EventKind, d domain.ScreenData) (task.Outcome, error)
}

// takeScreen seats p's steering viewer at the task's screen, which drops the one who held it to watch, and tells the
// change. It gives the viewer and the name its person shows by.
func (s *server) takeScreen(ctx context.Context, p screenPass) (*conversation.Viewer, string) {
	name := s.namesOf(ctx, p.Person).label(p.Person)
	v := s.screenSeat.Join(p.Task, p.Person, name, true)
	s.screenHands(ctx, p, name, domain.KindScreenTaken)
	return v, name
}

// handBack takes v from the screen seat as its viewer goes, and tells the change when v still held it: a viewer another
// person dropped hands nothing back.
func (s *server) handBack(ctx context.Context, p screenPass, v *conversation.Viewer, name string) {
	if s.screenSeat.Leave(p.Task, v) {
		s.screenHands(context.WithoutCancel(ctx), p, name, domain.KindScreenReturned)
	}
}

// screenHands keeps the row of a change of hands and types its line into the agent's session, which holds it as any
// line of moor's while the agent cannot take one. A failure of either is logged: the screen goes on.
func (s *server) screenHands(ctx context.Context, p screenPass, name string, kind domain.EventKind) {
	if s.deps.ScreenLog != nil {
		if _, err := s.deps.ScreenLog.RecordScreen(ctx, p.Task, kind, domain.ScreenData{By: p.Person, Box: p.Box}); err != nil {
			slog.WarnContext(ctx, "keep a change of hands on the screen", "task", p.Task, "kind", kind, "err", err)
		}
	}
	if _, err := s.deps.Terms.Type(ctx, p.Task, domain.ScreenLine(kind, name, p.Box), ""); err != nil {
		slog.WarnContext(ctx, "tell the agent of a change of hands on the screen", "task", p.Task, "kind", kind, "err", err)
	}
}

// screenHand is who holds the task's screen as a person sees it: nobody, them, or someone else.
type screenHand struct {
	Holder string
	Yours  bool
}

func (s *server) screenHandOf(ctx context.Context, id domain.TaskID) screenHand {
	holder, name := s.screenSeat.Holder(id)
	return screenHand{Holder: name, Yours: holder != "" && holder == personOf(ctx)}
}

// says is the strip's sentence while someone holds the screen, empty while nobody does.
func (h screenHand) says() string {
	switch {
	case h.Yours:
		return "You have the screen."
	case h.Holder != "":
		return h.Holder + " has the screen."
	}
	return ""
}
