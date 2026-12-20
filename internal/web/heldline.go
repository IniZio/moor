package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// input takes a line a person typed to a task. One typed before the task's agent is up is kept as a held line, which
// the task's start carries to the runner; any other is typed through the replica that holds the link.
func (s *server) input(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	t, err := s.deps.Tasks.Load(r.Context(), id)
	if err == nil && waitsStart(t.State) && s.deps.Messages != nil {
		s.holdLine(w, r, t)
		return
	}
	s.routed("/input", s.inputHere)(w, r)
}

// waitsStart tells whether a task in state s has no agent to type to yet, so a line typed to it waits for the start.
func waitsStart(s domain.State) bool { return s == domain.Queued || s == domain.Starting }

// holdLine keeps a line typed to a task that has not started as a held message. It is refused, as a typed line is,
// while someone else holds the keyboard.
func (s *server) holdLine(w http.ResponseWriter, r *http.Request, t domain.Task) {
	text, ok := typedText(w, r)
	if !ok {
		return
	}
	by := personOf(r.Context())
	if h, name := s.seats.holder(t.ID); h != "" && h != by {
		w.Header().Set(keyboardHeader, name)
		refuse(w, r, http.StatusConflict, seatHeld(name).Error())
		return
	}
	d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped, ID: newLineID(), Held: domain.HeldStart}
	if _, err := s.deps.Messages.RecordMessage(r.Context(), t.ID, d); err != nil {
		serverError(w, r, err)
		return
	}
	s.handLate(context.WithoutCancel(r.Context()), t.ID, d)
	sentQuietly(w, r, true)
}

// handLate types a held line whose task got its agent up while the line was kept, as the start that carries held lines
// may have gone before it. The runner drops a line it holds or typed already.
func (s *server) handLate(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil || waitsStart(t.State) || !t.State.HasSession() {
		return
	}
	if _, here, err := s.deps.Terms.TermHolder(ctx, id); err != nil || !here {
		return
	}
	if _, err := s.deps.Terms.TypeHeld(ctx, id, d.Text, d.ID); err != nil && !errors.Is(err, domain.ErrNoSession) {
		slog.WarnContext(ctx, "type a held line", "task", id, "err", err)
	}
}
