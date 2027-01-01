package web

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// ScreenLog keeps each change of hands on a task's screen as a row of the task, kind domain.KindScreenTaken or
// domain.KindScreenReturned.
type ScreenLog interface {
	RecordScreen(ctx context.Context, id domain.TaskID, kind domain.EventKind, d domain.ScreenData) (task.Outcome, error)
}

// screenSeated is a steering viewer in the seat of its display, kept by key, and the name its person shows by.
type screenSeated struct {
	v    *conversation.Viewer
	key  domain.TaskID
	name string
}

// takeScreen seats p's steering viewer at the screen's seat, which drops the one who held it to watch, and tells the
// change.
func (s *server) takeScreen(ctx context.Context, p screenPass) screenSeated {
	name, key := s.namesOf(ctx, p.Person).label(p.Person), s.seatKeyOf(ctx, p.Task)
	v := s.screenSeat.Join(key, p.Person, name, true)
	s.screenHands(ctx, p, name, domain.KindScreenTaken, "")
	return screenSeated{v: v, key: key, name: name}
}

// handBack takes the viewer from the screen seat as it goes, and tells the change when it still held it: a viewer
// another person dropped hands nothing back.
func (s *server) handBack(ctx context.Context, p screenPass, seat screenSeated) {
	if s.screenSeat.Leave(seat.key, seat.v) {
		s.screenHands(context.WithoutCancel(ctx), p, seat.name, domain.KindScreenReturned, "")
	}
}

// seatKeyOf is the key of the screen seat of key's display, which the Box page and the task page share: a held Box's
// own, also for the task working in it, else the task's.
func (s *server) seatKeyOf(ctx context.Context, key domain.TaskID) domain.TaskID {
	if domain.IsHeldBox(key) {
		return key
	}
	t, err := s.deps.Tasks.Load(ctx, key)
	if err != nil {
		return key
	}
	if b, err := s.taskBox(ctx, t); err == nil && b.Key != "" {
		return b.Key
	}
	return key
}

// screenHands keeps the row of a change of hands and types its line into the agent's session, which holds it as any
// line of moor's while the agent cannot take one. A failure of either is logged: the screen goes on.
func (s *server) screenHands(ctx context.Context, p screenPass, name string, kind domain.EventKind, why string) {
	if p.Task = s.toldOfScreen(ctx, p.Task); p.Task == "" {
		return
	}
	if s.deps.ScreenLog != nil {
		if _, err := s.deps.ScreenLog.RecordScreen(ctx, p.Task, kind, domain.ScreenData{By: p.Person, Box: p.Box, Why: why}); err != nil {
			slog.WarnContext(ctx, "keep a change of hands on the screen", "task", p.Task, "kind", kind, "err", err)
		}
	}
	if _, err := s.deps.Terms.Type(ctx, p.Task, domain.ScreenLine(kind, name, p.Box), ""); err != nil {
		slog.WarnContext(ctx, "tell the agent of a change of hands on the screen", "task", p.Task, "kind", kind, "err", err)
	}
}

// toldOfScreen is the task whose rows and agent hear of a change of hands on the screen of key: the task itself, or the
// one working in a held Box, none when no task works in it.
func (s *server) toldOfScreen(ctx context.Context, key domain.TaskID) domain.TaskID {
	if !domain.IsHeldBox(key) {
		return key
	}
	b, _ := s.heldBox(ctx, key)
	return b.Task
}

// screenHand is who holds the task's screen as a person sees it: nobody, them, or someone else.
type screenHand struct {
	Holder string
	Yours  bool
}

// screenHandOf reads the rows, which every replica sees, not the seat, which only the replica with the link has.
func (s *server) screenHandOf(ctx context.Context, rows []domain.EventRow) screenHand {
	d, ok := domain.ScreenHeld(rows)
	if !ok {
		return screenHand{}
	}
	return screenHand{Holder: s.namesOf(ctx, d.By).label(d.By), Yours: d.By == personOf(ctx)}
}

const screenRestarted = "the portal restarted"

// ScreenHands keeps a task's rows true to its screen seat on the replica that takes up its machine's link.
type ScreenHands struct{ s *server }

// NewScreenHands is the ScreenHands of the portal deps wire, whose ScreenSeat the handler shares.
func NewScreenHands(cfg Config, deps Deps) *ScreenHands { return &ScreenHands{s: newServer(cfg, deps)} }

// TookUp hands back each screen the rows say is held while no steering viewer of it is here, on the link's new replica.
func (h *ScreenHands) TookUp(ctx context.Context, ids []domain.TaskID) {
	for _, id := range ids {
		rows, err := h.s.eventsAfter(ctx, id, 0)
		if err != nil {
			slog.WarnContext(ctx, "read who holds the screen", "task", id, "err", err)
			continue
		}
		d, held := domain.ScreenHeld(rows)
		if person, _ := h.s.screenSeat.Holder(h.s.seatKeyOf(ctx, id)); !held || person != "" {
			continue
		}
		p := screenPass{Person: d.By, Task: id, Box: d.Box}
		h.s.screenHands(ctx, p, h.s.namesOf(ctx, d.By).label(d.By), domain.KindScreenReturned, screenRestarted)
	}
}

// screenHandFor serves POST /api/tasks/{id}/box-screen/hand?saw=take|back, what the strip's button said: the rows answer
// whether to act, so taking what one holds, or handing back what one does not, does nothing.
func (s *server) screenHandFor(w http.ResponseWriter, r *http.Request) {
	saw := r.URL.Query().Get("saw")
	if saw != "take" && saw != "back" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "saw is take or back"})
		return
	}
	_, rows, err := s.loadRun(r.Context(), taskID(r))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"act": s.screenHandOf(r.Context(), rows).Yours == (saw == "back")})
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
