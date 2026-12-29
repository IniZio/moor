package task

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// timed is a note of phase at now.
func (e env) timed(phase string) row {
	return row{domain.KindNote, domain.NoteData{Text: domain.NoteText(phase, e.now.UTC().Format(time.RFC3339Nano))}}
}

// park has a task that waited long for a person give up its slot. Its ask stays open and its deadline stands. A command
// that runs past the run's deadline is cut, with the note that says so.
func (e env) park(t domain.Task) decision {
	rows := []row{e.timed(domain.PhaseParked)}
	if t.CommandOutlivesRun(e.now) {
		var note row
		t, note = e.cut(t)
		rows = append(rows, note)
	}
	t.Awaits, t.IdleUntil = t.Awaits.Parked(), time.Time{}
	return decision{task: t, rows: rows}
}

// revived notes a revive once: a second report inside domain.ReviveAgainWithin, as a replica that raced the first
// sends, writes nothing. A task that rested on its slot gives it up as a park does, since its Boxes stopped with the host;
// one whose agent was mid-turn keeps it.
func (s *Service) revived(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if !t.State.HasSession() {
		return decision{}, fmt.Errorf("task %s: %w: a revive needs a task with a session, not one that is %s", t.ID, domain.ErrRefused, t.State)
	}
	last, found, err := s.store.NewestNote(ctx, t.ID, domain.PhaseRevived)
	if err != nil {
		return decision{}, fmt.Errorf("look for the revived note of %s: %w", t.ID, err)
	}
	if found && e.now.Sub(last.At) < domain.ReviveAgainWithin {
		return decision{task: t}, nil
	}
	mid := t.RevivedMidTurn()
	note := row{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseRevived, domain.RevivedWords(r.Summary, mid))}}
	if mid || !t.Awaits.HoldsSlot() {
		return decision{task: t, rows: []row{note}}, nil
	}
	d := e.park(t)
	d.rows = append([]row{note}, d.rows...)
	return d, nil
}

// turnHeard is a turn's end, which a waiting task takes apart from every other.
func (s *Service) turnHeard(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if t.State == domain.Waiting {
		return s.waitingTurnEnded(ctx, e, t, r)
	}
	return s.turnEnded(ctx, e, t, r)
}

// waitingTurnEnded notes the end of a waiting task's turn, once, so the same end heard after the wait changes nothing. On
// a task that waits for a person and holds its slot it starts the time after which the task gives the slot up, and a
// task's own ask for its slot outlives the turn that asked.
func (s *Service) waitingTurnEnded(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	text := turnText(r)
	have, err := s.store.HasNote(ctx, t.ID, text)
	if err != nil || have {
		return decision{task: t}, wrapIf("look for the turn note of "+string(t.ID), err)
	}
	if t.Awaits == domain.AwaitsPerson {
		t.IdleUntil = e.now.Add(domain.ParkAfter)
	}
	if t.SelfAsked() {
		t.SelfWake = domain.SelfWakeTurnEnded
	}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
}

// answeredParked is an answer to a task that gave up its slot: it waits for one, to run when no ask stays open. An
// answered task has no ask left to expire, so its deadline goes.
func (e env) answeredParked(t domain.Task, open int) decision {
	was := t.Awaits
	if open > 0 {
		return e.wantSlot(t)
	}
	t.Awaits, t.Deadline = domain.AwaitsSlot, time.Time{}
	return decision{task: t, write: was != domain.AwaitsSlot}
}

func (e env) wantSlot(t domain.Task) decision {
	switch t.Awaits {
	case domain.AwaitsParked:
		t.Awaits = domain.AwaitsSlotAsked
	case domain.AwaitsIdleParked:
		t.Awaits, t.Deadline = domain.AwaitsWoken, time.Time{}
	case domain.AwaitsPerson, domain.AwaitsStarted, domain.AwaitsSlotAsked, domain.AwaitsSlot, domain.AwaitsIdle, domain.AwaitsWoken:
		return decision{task: t}
	}
	return decision{task: t, write: true}
}

// askedByItself is a task that gave up its slot whose agent's session began a turn with no line typed, such as on a
// background command's end: it asks for its slot as a message's wake does, with a row that says what woke it, once per
// person's input.
func (e env) askedByItself(t domain.Task) decision {
	d, _ := e.selfAsk(t)
	return d
}

// selfAsk is an ask for its slot, with no person's input since the last, by a task that gave it up: its agent began a
// turn, or called for a Box. The first such ask is the task's one slot-back by itself, with a row that says what woke it.
// A later one leaves it parked, with one row that says so, and refused tells it. A task that asks for its slot already
// asks still.
func (e env) selfAsk(t domain.Task) (decision, bool) {
	switch {
	case t.WantsSlot() && t.SelfWake == domain.SelfWakeTurnEnded:
		t.SelfWake = domain.SelfWakeTaken
		return decision{task: t, write: true}, false
	case t.WantsSlot():
		return decision{task: t}, false
	case t.SelfWake == domain.SelfWakeLeft:
		d := e.wantSlot(t)
		d.task.SelfWake, d.task.SelfAskEnd, d.write = domain.SelfWakeTaken, t.Deadline, true
		d.rows = []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseSlotAsked, domain.BeganByItself)}}}
		return d, false
	case t.SelfWake == domain.SelfWakeTaken:
		t.SelfWake = domain.SelfWakeRefused
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseSlotRefused, domain.StaysParked)}}}}, true
	}
	return decision{task: t}, true
}

// withdrawn is a task whose own ask for its slot outlived the turn that asked: it goes back to the wait it left, with
// its one slot-back by itself not spent, and no line is owed to its agent. Its end is where it was before the ask, as
// only a person's input moves a thread's idle end.
func (e env) withdrawn(t domain.Task) decision {
	t.Awaits, t.SelfWake = t.Awaits.Withdrawn(), domain.SelfWakeLeft
	t.Deadline, t.SelfAskEnd = t.SelfAskEnd, time.Time{}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseSlotWithdrawn, domain.TurnEndedFirst)}}}}
}

// askedParked is one more ask of a task that gave up its slot. One that only waited to run waits for a person again.
func (e env) askedParked(t domain.Task) decision {
	if t.Awaits != domain.AwaitsSlot {
		return decision{task: t}
	}
	t.Awaits = domain.AwaitsSlotAsked
	if t.StartedBy.Kind() == domain.PersonEvent {
		t.Deadline = e.after(e.cfg.AskExpiry)
	}
	return decision{task: t, write: true}
}

// WantSlot has a task that gave up its slot wait to get it back, as its agent needs a Box or publishes. Only the agent's
// own calls reach it: a person's goes to PersonWantsSlot. It is refused with
// domain.ErrParkedUntilReply when the task took its slot back by itself since a person's last input. It changes nothing
// on any other task.
func (s *Service) WantSlot(ctx context.Context, id domain.TaskID) (Outcome, error) {
	refused := false
	out, err := s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if !t.GaveUpSlot() {
			return decision{task: t}, nil
		}
		var d decision
		d, refused = e.selfAsk(t)
		return d, nil
	})
	if err == nil && refused {
		err = fmt.Errorf("task %s: %w", id, domain.ErrParkedUntilReply)
	}
	return out, err
}

// PersonWantsSlot has a task that gave up its slot wait to get it back, as a person sent an answer to it again. It is a
// person's input, so it gives the task back its one slot-back by itself and is never refused. It changes nothing on any
// other task.
func (s *Service) PersonWantsSlot(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, byPerson(func(_ context.Context, e env, t domain.Task) (decision, error) {
		if !t.GaveUpSlot() {
			return decision{task: t}, nil
		}
		d := e.wantSlot(t)
		if d.write {
			d.rows = []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseSlotAsked, domain.AnswerSentAgain)}}}
		}
		return d, nil
	}))
}

// slotBack gives a task that wants its slot one again: it runs when its asks are all answered, and otherwise waits for
// a person as before it gave the slot up. A thread runs for the reason of what woke it. A task's own ask whose turn
// ended before the slot came is withdrawn instead.
func (e env) slotBack(t domain.Task, _ Report) (decision, error) {
	if !t.WantsSlot() {
		return decision{}, fmt.Errorf("task %s: %w: a %s task does not wait for its slot", t.ID, domain.ErrRefused, t.State)
	}
	if t.SelfAsked() && t.SelfWake == domain.SelfWakeTurnEnded {
		return e.withdrawn(t), nil
	}
	byItself := t.SelfAsked()
	note := e.timed(domain.PhaseSlotBack)
	if t.Awaits == domain.AwaitsSlotAsked {
		t.Awaits = domain.AwaitsPerson
		return decision{task: t, rows: []row{note}}, nil
	}
	back := op{signal: domain.Answered, reason: "answered, and its machine has a slot for it again"}
	switch {
	case t.Awaits == domain.AwaitsWoken && byItself:
		back = op{signal: domain.Steered, reason: domain.ReasonBeganByItselfSlotBack}
	case t.Awaits == domain.AwaitsWoken:
		back = op{signal: domain.Steered, reason: domain.ReasonWokenSlotBack}
	}
	d, err := e.awaitTurn(e.run(t, back))
	d.rows = append(d.rows, note)
	return d, err
}
