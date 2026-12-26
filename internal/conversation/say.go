package conversation

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// WaitsStart tells whether a task in state s has no agent to type to yet, so a line said to it waits for the start.
func WaitsStart(s domain.State) bool { return s == domain.Queued || s == domain.Starting }

// Say types a person's line here or through the replica that holds the link, and says whether the runner held it for
// an agent not ready for input; its error reads as why it failed.
func (s *Service) Say(ctx context.Context, id domain.TaskID, by domain.Person, text string) (bool, error) {
	return s.reach(ctx, id, by, text, func() (bool, error) {
		_, held, err := s.SayHere(ctx, id, by, text)
		return held, err
	})
}

// SayHere types a line a person said into the session on this replica, and keeps it as a message of the task's
// conversation once the runner took it or held it, held with what it waits for. A line that failed to save is logged:
// it reached the agent all the same.
func (s *Service) SayHere(ctx context.Context, id domain.TaskID, by domain.Person, text string) (task.Outcome, bool, error) {
	line := newLineID()
	out, waits, err := s.typeAs(ctx, id, by, text, line)
	if err != nil || s.d.Messages == nil {
		return out, waits != "", err
	}
	d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped}
	if waits != "" {
		d.ID, d.Held = line, waits
	}
	if _, rerr := s.d.Messages.RecordMessage(context.WithoutCancel(ctx), id, d); rerr != nil {
		slog.WarnContext(ctx, "keep a typed line", "task", id, "err", rerr)
	}
	return out, waits != "", nil
}

// Holds tells whether a line said to t is kept for its start with Hold, as t has no agent yet.
func (s *Service) Holds(t domain.Task) bool { return WaitsStart(t.State) && s.d.Messages != nil }

// Hold keeps a line said to a task that has not started as a held message, which the task's start carries to the
// runner. It is refused, as a typed line is, while someone else holds the keyboard.
func (s *Service) Hold(ctx context.Context, id domain.TaskID, by domain.Person, text string) error {
	if err := s.seatFree(id, by); err != nil {
		return err
	}
	d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped, ID: newLineID(), Held: domain.HeldStart}
	if _, err := s.d.Messages.RecordMessage(ctx, id, d); err != nil {
		return fmt.Errorf("hold a line for %s: %w", id, err)
	}
	s.HandHeld(context.WithoutCancel(ctx), id, d)
	return nil
}

// HandHeld types a held line whose task has its agent up, when this replica holds the task's link, as the start that
// carries held lines may have gone. The runner drops a line it holds or typed already.
func (s *Service) HandHeld(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	t, err := s.d.Tasks.Load(ctx, id)
	if err != nil || WaitsStart(t.State) || !t.State.HasSession() {
		return
	}
	if _, here, err := s.d.Lines.TermHolder(ctx, id); err != nil || !here {
		return
	}
	if _, err := s.d.Lines.TypeHeld(ctx, id, d.Line(), d.ID); err != nil && !errors.Is(err, domain.ErrNoSession) {
		slog.WarnContext(ctx, "type a held line", "task", id, "err", err)
	}
}

// reach runs here when this replica holds the task's link, and says text through the one that does otherwise. The
// error of here reads as why the line failed.
func (s *Service) reach(ctx context.Context, id domain.TaskID, by domain.Person, text string, here func() (bool, error)) (bool, error) {
	holder, ours, err := s.d.Lines.TermHolder(ctx, id)
	if err == nil && !ours {
		return s.d.Peers.SayAt(ctx, holder, id, by, text) //nolint:wrapcheck // the error is what a person reads
	}
	held := false
	if err == nil {
		held, err = here()
	}
	var seat SeatHeld
	if err == nil || errors.As(err, &seat) {
		return held, err
	}
	if why := Why(ctx, s.d.Tasks, id, err); why != "" {
		return false, Refusal(why)
	}
	return false, err
}

// typeAs types text into the session on this replica as by, the way a person at the message box does. It says what the
// line waits for when the runner held it, empty when it went in; line names a person's line, which the runner notes by
// it once it went in.
func (s *Service) typeAs(ctx context.Context, id domain.TaskID, by domain.Person, text, line string) (task.Outcome, string, error) {
	if err := s.seatFree(id, by); err != nil {
		return task.Outcome{}, "", err
	}
	out, err := s.d.Act.Steer(ctx, id)
	if err != nil {
		return out, "", fmt.Errorf("steer %s: %w", id, err)
	}
	waits, err := s.d.Lines.Type(ctx, id, text, line)
	if err != nil {
		return out, "", fmt.Errorf("type to %s: %w", id, err)
	}
	return out, waits, nil
}

// seatFree refuses by while another person holds the keyboard.
func (s *Service) seatFree(id domain.TaskID, by domain.Person) error {
	if h, name := s.d.Keyboard.Holder(id); h != "" && h != by {
		return SeatHeld(name)
	}
	return nil
}

// newLineID names a line a person typed, so the runner can say when a line it held went in.
func newLineID() string {
	return "line-" + rand.Text()
}
