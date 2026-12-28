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

// park has a task that waited long for a person give up its slot. Its ask stays open and its deadline stands.
func (e env) park(t domain.Task) decision {
	t.Awaits, t.IdleUntil = t.Awaits.Parked(), time.Time{}
	return decision{task: t, rows: []row{e.timed(domain.PhaseParked)}}
}

// turnHeard is a turn's end, which a waiting task takes apart from every other.
func (s *Service) turnHeard(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if t.State == domain.Waiting {
		return s.waitingTurnEnded(ctx, e, t, r)
	}
	return s.turnEnded(ctx, e, t, r)
}

// waitingTurnEnded notes the end of a waiting task's turn, once, so the same end heard after the wait changes nothing. On
// a task that waits for a person and holds its slot it starts the time after which the task gives the slot up.
func (s *Service) waitingTurnEnded(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	text := turnText(r)
	have, err := s.store.HasNote(ctx, t.ID, text)
	if err != nil || have {
		return decision{task: t}, wrapIf("look for the turn note of "+string(t.ID), err)
	}
	if t.Awaits == domain.AwaitsPerson {
		t.IdleUntil = e.now.Add(domain.ParkAfter)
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
// background command's end: it asks for its slot as a message's wake does, with a row that says what woke it.
func (e env) askedByItself(t domain.Task) decision {
	d := e.wantSlot(t)
	if d.write {
		d.rows = []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseSlotAsked, domain.BeganByItself)}}}
	}
	return d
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

// WantSlot has a task that gave up its slot wait to get it back, as its agent needs a Box. It changes nothing on any
// other task.
func (s *Service) WantSlot(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if !t.GaveUpSlot() {
			return decision{task: t}, nil
		}
		return e.wantSlot(t), nil
	})
}

// slotBackHeard gives a task that wants its slot one again, as slotBack does, once it has read what woke it.
func (s *Service) slotBackHeard(ctx context.Context, e env, t domain.Task, _ Report) (decision, error) {
	byItself, err := s.wokeByItself(ctx, t.ID)
	if err != nil {
		return decision{}, err
	}
	return e.slotBack(t, byItself)
}

// wokeByItself tells whether the agent's own turn woke the task since it last gave up its slot: the first wake after the
// park writes the row, and any later one asks for a slot it already asks for.
func (s *Service) wokeByItself(ctx context.Context, id domain.TaskID) (bool, error) {
	asked, found, err := s.store.NewestNote(ctx, id, domain.PhaseSlotAsked)
	if err != nil || !found {
		return false, wrapIf("look for the slot ask of "+string(id), err)
	}
	parked, _, err := s.store.NewestNote(ctx, id, domain.PhaseParked)
	if err != nil {
		return false, fmt.Errorf("look for the park of %s: %w", id, err)
	}
	return asked.Seq > parked.Seq, nil
}

// slotBack gives a task that wants its slot one again: it runs when its asks are all answered, and otherwise waits for
// a person as before it gave the slot up. A thread runs for the reason of what woke it.
func (e env) slotBack(t domain.Task, byItself bool) (decision, error) {
	if !t.WantsSlot() {
		return decision{}, fmt.Errorf("task %s: %w: a %s task does not wait for its slot", t.ID, domain.ErrRefused, t.State)
	}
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
