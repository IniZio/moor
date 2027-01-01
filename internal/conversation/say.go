package conversation

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// WaitsStart tells whether a task in state s has no agent to type to yet, so a line said to it waits for the start.
func WaitsStart(s domain.State) bool { return s == domain.Queued || s == domain.Starting }

// Say types a person's line here or through the replica that holds the link, and says whether the runner held it for
// an agent not ready for input; its error reads as why it failed.
func (s *Service) Say(ctx context.Context, id domain.TaskID, by domain.Person, text string) (bool, error) {
	return s.reach(ctx, id, by, text, Peers.SayAt, func() (bool, error) {
		_, held, err := s.SayHere(ctx, id, by, text)
		return held, err
	})
}

// TypeHere types a line moor wrote for by, such as an ask's answer, into the session on this replica and keeps no
// message of it: the agent's log copy is its one row. It says whether the runner held it.
func (s *Service) TypeHere(ctx context.Context, id domain.TaskID, by domain.Person, text string) (bool, error) {
	return s.typeMoors(ctx, id, by, text, "This line")
}

// typeMoors is TypeHere, with what naming the line in the note of one that woke its task and was not typed.
func (s *Service) typeMoors(ctx context.Context, id domain.TaskID, by domain.Person, text, what string) (bool, error) {
	_, waits, err := s.typeAs(ctx, id, by, text, "")
	if u, ok := errors.AsType[untyped](err); ok && u.woke {
		s.noteUntyped(ctx, id, what, u)
	}
	return waits != "", err
}

// SayHere types a line a person said into the session on this replica, and keeps it as a message of the task's
// conversation once the runner took it or held it, held with what it waits for. Echo posts it in the task's chat thread
// at once. A line that failed to save is logged: it reached the agent all the same. A line that woke its task and then
// failed to type is kept too, with a note of why, so the wake is never a row with nothing after it.
func (s *Service) SayHere(ctx context.Context, id domain.TaskID, by domain.Person, text string) (task.Outcome, bool, error) {
	line := newLineID()
	out, waits, err := s.typeAs(ctx, id, by, text, line)
	if u, ok := errors.AsType[untyped](err); ok && u.woke {
		s.keepUntyped(ctx, id, by, text, u)
	}
	if err == nil && s.d.Echo != nil {
		s.d.Echo.Typed(context.WithoutCancel(ctx), id, by, text, line)
	}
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

// Road is where a line a person says to t goes now, the same whatever surface it was written on. A line to hold when no
// Messages keep lines goes to the session, which answers why.
func (s *Service) Road(ctx context.Context, t domain.Task) domain.LineRoad {
	road := s.road(ctx, t)
	if road == domain.LineHeld && s.d.Messages == nil {
		return domain.LineTyped
	}
	return road
}

// road is t's domain.LineRoad now. The newer run is read only when it can change the road: for an ended task whose
// window would end by now under one. A failed read leaves the line to the session's own answer.
func (s *Service) road(ctx context.Context, t domain.Task) domain.LineRoad {
	now := time.Now
	if s.d.Now != nil {
		now = s.d.Now
	}
	newer := false
	if t.ContainersGone(now(), true) && s.d.Newer != nil {
		var err error
		if newer, err = s.d.Newer.HasNewer(ctx, t); err != nil {
			slog.WarnContext(ctx, "look for a newer run", "task", t.ID, "err", err)
			return domain.LineTyped
		}
	}
	return t.LineRoad(now(), newer)
}

// Hold keeps a line said to a task on domain.LineHeld as a held message, for its start or for its machine to type. It is
// refused, as a typed line is, while someone else holds the keyboard.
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

// HandHeld types a held line into its task's session when the line's road leads there now, as for a running task or a
// done one inside its keep window, and this replica holds the task's link. The start that carries held lines may have
// gone. The runner drops a line it holds or typed already.
func (s *Service) HandHeld(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	t, err := s.d.Tasks.Load(ctx, id)
	if err != nil || s.road(ctx, t) != domain.LineTyped {
		return
	}
	if _, here, err := s.d.Lines.TermHolder(ctx, id); err != nil || !here {
		return
	}
	if _, err := s.d.Lines.TypeHeld(ctx, id, d.Line(), d.ID); err != nil && !errors.Is(err, domain.ErrNoSession) {
		slog.WarnContext(ctx, "type a held line", "task", id, "err", err)
	}
}

// reach runs here when this replica holds the task's link, and there with the replica that does otherwise. The error
// of here reads as why the line failed.
func (s *Service) reach(ctx context.Context, id domain.TaskID, by domain.Person, text string, there sayAt, here func() (bool, error)) (bool, error) {
	holder, ours, err := s.d.Lines.TermHolder(ctx, id)
	if err == nil && !ours {
		return there(s.d.Peers, ctx, holder, id, by, text)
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
		return out, "", fmt.Errorf("type to %s: %w", id, untyped{err: err, woke: task.Woke(out)})
	}
	return out, waits, nil
}

// untyped is a line the steer took and the session did not, and whether that steer woke the task.
type untyped struct {
	err  error
	woke bool
}

func (u untyped) Error() string { return u.err.Error() }
func (u untyped) Unwrap() error { return u.err }

// keepUntyped keeps a line by that woke task id and was not typed as by's message, and a note beside it of why. Failing
// to save is logged: the caller is told the line failed all the same.
func (s *Service) keepUntyped(ctx context.Context, id domain.TaskID, by domain.Person, text string, u untyped) {
	ctx = context.WithoutCancel(ctx)
	if s.d.Messages != nil {
		d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped}
		if _, err := s.d.Messages.RecordMessage(ctx, id, d); err != nil {
			slog.WarnContext(ctx, "keep a line not typed", "task", id, "err", err)
		}
	}
	s.noteUntyped(ctx, id, "This line", u)
}

// noteUntyped notes on task id that what, which woke it, was not typed to the agent, and why in words a person reads. A
// fault with no such words, such as a closed connection, reads as AgentUnreached and goes to the log alone, so no
// internal address reaches a page. Failing to save the note is logged.
func (s *Service) noteUntyped(ctx context.Context, id domain.TaskID, what string, u untyped) {
	ctx = context.WithoutCancel(ctx)
	why := plain(ctx, s.d.Tasks, id, "type to a task its line woke", u.err)
	if s.d.Notes == nil {
		return
	}
	note := what + " was not typed to the agent: " + strings.TrimSuffix(why, ".") + "."
	if _, err := s.d.Notes.RecordNote(ctx, id, note); err != nil {
		slog.WarnContext(ctx, "note a line not typed", "task", id, "err", err)
	}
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
