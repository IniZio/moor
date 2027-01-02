package task

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// simple runs a decision that needs only the task.
func (s *Service) simple(ctx context.Context, id domain.TaskID, fn func(env, domain.Task) (decision, error)) (Outcome, error) {
	return s.apply(ctx, id, func(_ context.Context, e env, t domain.Task) (decision, error) { return fn(e, t) })
}

// End is a person ending a task a person started. It ends as done, with or without a page.
func (s *Service) End(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.PersonEnded, settled: []domain.State{domain.Done}, reason: "ended by person"})
	})
}

// Cancel ends a task that has not finished. It tells the caller which job to stop.
func (s *Service) Cancel(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.Cancel, settled: []domain.State{domain.Cancelled}, reason: domain.ReasonStopped, effects: stopJob})
	})
}

// TimeLimit fails a running task whose deadline has passed, ends a waiting one whose ask expired unanswered, and
// returns a running one past its idle time to done. A task that waited long for a person gives up its slot. Before then
// it changes nothing.
func (s *Service) TimeLimit(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		switch live := t.State == domain.Running || t.State == domain.Waiting; {
		case live && !t.Due(e.now):
			return decision{task: t}, nil
		case t.State == domain.Running && stuck(t, e.now):
			return s.stuck(ctx, e, t)
		case t.WaitsForStarted():
			return e.run(t, op{signal: domain.TimeLimit, settled: []domain.State{domain.Failed}, reason: "the tasks it started did not all end in time"})
		case t.ParkDue(e.now) && (t.Deadline.IsZero() || e.now.Before(t.Deadline)):
			return e.park(t), nil
		case t.Idle():
			return e.run(t, op{signal: domain.TurnEnded, settled: []domain.State{domain.Done}, reason: domain.ReasonIdleEnded})
		case e.idlesWithCommand(t):
			return e.commandDue(t)
		case t.State == domain.Waiting:
			return e.run(t, op{signal: domain.AskExpired, settled: []domain.State{domain.Unanswered}, reason: "nobody answered the ask in time"})
		case t.State == domain.Running && (t.Deadline.IsZero() || e.now.Before(t.Deadline)):
			return e.run(t, op{signal: domain.TurnEnded, reason: e.idleReason(t)})
		}
		return e.run(t, op{signal: domain.TimeLimit, settled: []domain.State{domain.Failed}, reason: "time limit reached"})
	})
}

// idlesWithCommand tells a free prompt whose turn ended while a command of its run runs, before the run's deadline or past
// it.
func (e env) idlesWithCommand(t domain.Task) bool {
	return t.State == domain.Running && e.flow(t) != domain.Threaded && !t.IdleUntil.IsZero() && (t.CommandHolds(e.now) || t.CommandOutlivesRun(e.now))
}

// commandDue leaves a free prompt whose command holds it running, and has one whose command runs on to the run's deadline
// done as an idle one is, with the command cut and the note that says so.
func (e env) commandDue(t domain.Task) (decision, error) {
	if t.CommandHolds(e.now) {
		return decision{task: t}, nil
	}
	t, note := e.cut(t)
	d, err := e.run(t, op{signal: domain.TurnEnded, reason: e.idleReason(t)})
	d.rows = append(d.rows, note)
	return d, err
}

// MachineRevoked fails a task whose machine was revoked while it started or ran, and cancels a waiting Prepare task, which
// no other machine takes.
func (s *Service) MachineRevoked(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if t.Prepare != nil && (t.State == domain.Queued || t.State == domain.Cancelled) {
			return e.run(t, op{signal: domain.Cancel, settled: []domain.State{domain.Cancelled}, reason: domain.ReasonMachineRevoked})
		}
		return e.run(t, op{signal: domain.RunnerRevoked, settled: []domain.State{domain.Failed}, reason: domain.ReasonMachineRevoked})
	})
}

// WithdrawPrepare ends a Prepare task whose state would serve no task. Its host's next tick stops what runs of it.
func (s *Service) WithdrawPrepare(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if t.Prepare == nil || !t.State.Live() {
			return decision{task: t}, nil
		}
		return e.run(t, op{signal: domain.Cancel, settled: []domain.State{domain.Cancelled}, reason: domain.ReasonBoxImageChanged, effects: stopJob})
	})
}

// newerRun asks the store only for a done or failed task, the only kind that keeps containers.
func (s *Service) newerRun(ctx context.Context, t domain.Task) (bool, error) {
	if !t.Ended() {
		return false, nil
	}
	newer, err := s.store.HasNewer(ctx, t)
	return newer, wrapIf("look for a newer run of "+string(t.ID), err)
}

// Released records, once, that the keep window of a done or failed task has ended, so its containers may be
// removed. It is refused before the window ends, for a task whose window has no end, and for a task that is not
// done or failed, such as one a teammate reopened inside its window. The window of a task a newer run of the same
// work followed ends sooner, as domain.Task.KeptUntil says.
func (s *Service) Released(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if until := t.KeptUntil(newer); !t.Ended() || until.IsZero() || e.now.Before(until) {
			return decision{}, fmt.Errorf("task %s: %w: no keep window has ended on a %s task", id, domain.ErrRefused, t.State)
		}
		if done, err := s.releaseNoted(ctx, id); err != nil || done {
			return decision{task: t}, err
		}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseReleased, "keep window ended")}}}}, nil
	})
}

// ReleasedOverCap records, once, that a machine holding more than keep ended tasks releases this one, which ended before
// the keep it holds on to, and ends its keep window then, so it reads and refuses a steer as one whose window ended.
// It is refused for a task that is not done or failed, such as one a teammate reopened.
func (s *Service) ReleasedOverCap(ctx context.Context, id domain.TaskID, keep int) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if !t.Ended() {
			return decision{}, fmt.Errorf("task %s: %w: a %s task holds no ended task's place", id, domain.ErrRefused, t.State)
		}
		if done, err := s.releaseNoted(ctx, id); err != nil || done {
			return decision{task: t}, err
		}
		t.KeepUntil = e.now
		text := domain.NoteText(domain.PhaseReleased, fmt.Sprintf("the host keeps its %d most recent ended tasks", keep))
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
	})
}

// releaseNoted tells whether the task's release is noted already, by its keep window or by the machine's cap, so a
// release the runner did not take, sent again on the next tick, notes nothing twice.
func (s *Service) releaseNoted(ctx context.Context, id domain.TaskID) (bool, error) {
	_, found, err := s.store.NewestNote(ctx, id, domain.PhaseReleased)
	return found, wrapIf("look for the release note of "+string(id), err)
}

func wrapIf(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Steer is input into the session. A done task takes it only inside its keep window, and stays done with the input
// noted once: the agent starting a turn on it reopens the task, as Working says, so keys that start none, such as a
// slash command, leave it done.
func (s *Service) Steer(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, byPerson(func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if t.State != domain.Done {
			return e.steerLive(t)
		}
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if !t.Kept(e.now, newer) {
			return decision{}, fmt.Errorf("task %s: %w: keep window ended", id, domain.ErrRefused)
		}
		pending, err := s.inputPending(ctx, t)
		if err != nil || pending {
			return decision{task: t}, err
		}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.PhaseInput}}}}, nil
	}))
}

// steerLive is input into a live task's session. It wakes an idle task: one that holds its slot runs again at once, as a
// line typed into an idle agent begins a turn, and one that gave the slot up waits for it first. A task that waits for
// anything else, or runs, takes the input and stays as it is: the runner's reports of the session move a thread's task.
func (e env) steerLive(t domain.Task) (decision, error) {
	switch {
	case t.GaveUpSlot():
		return e.wantSlot(t), nil
	case !t.Takes(domain.Steered):
		return decision{task: t}, nil
	}
	return e.awaitTurn(e.run(t, op{signal: domain.Steered, settled: []domain.State{domain.Running, domain.Waiting}, reason: domain.ReasonWoken}))
}

// awaitTurn gives a thread's task that d moved to running the time by which its runner must report the agent working: a
// line typed into an idle agent begins a turn only when the agent takes it, and a slash command or a lone key begins none.
// A task whose agent is in a turn already waits for none: that turn's end idles it.
func (e env) awaitTurn(d decision, err error) (decision, error) {
	if err == nil && len(d.rows) > 0 && d.task.State == domain.Running && e.flow(d.task) == domain.Threaded && !d.task.InTurn() {
		d.task.IdleUntil = e.now.Add(domain.TurnBeginsWithin)
	}
	return d, err
}

// awaitsTurn tells a thread's task that waits for its runner to report the turn a message began.
func (e env) awaitsTurn(t domain.Task) bool {
	return t.State == domain.Running && e.flow(t) == domain.Threaded && !t.IdleUntil.IsZero()
}

// idleReason is why a running task past its idle time stops: a thread's agent began no turn after the line that ran it,
// and a free prompt's answered in its session.
func (e env) idleReason(t domain.Task) string {
	if e.flow(t) == domain.Threaded {
		return domain.ReasonNoTurn
	}
	return domain.ReasonIdleDone
}

// inputPending tells whether a person sent input to the task since its last move, which for a done task is the move
// to done.
func (s *Service) inputPending(ctx context.Context, t domain.Task) (bool, error) {
	input, found, err := s.store.NewestNote(ctx, t.ID, domain.PhaseInput)
	if err != nil || !found {
		return false, wrapIf("look for the input note of "+string(t.ID), err)
	}
	moved, found, err := s.store.NewestState(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("look for the newest state row of %s: %w", t.ID, err)
	}
	return !found || input.Seq > moved.Seq, nil
}

// working reopens a done task whose agent started a turn inside the keep window on a teammate's input sent since the
// task was done. A working line with no such input is the turn the person ended, heard again, and the end stands. On a
// running task, or one that waits for a person, it stops the idle time, as the agent works again, or says the review
// prompt was taken. An idle thread's task that holds its slot runs again, as its agent works, and a task that gave up its
// slot asks for it again. It changes nothing on a task in any other state.
func (s *Service) working(ctx context.Context, e env, t domain.Task, _ Report) (decision, error) {
	if d, woke, err := e.workWakes(t); woke {
		return d, err
	}
	if (t.State == domain.Running || t.State == domain.Waiting && !t.Idle()) && !t.IdleUntil.IsZero() {
		t.IdleUntil = time.Time{}
		return decision{task: t, write: true}, nil
	}
	if t.State == domain.Delivering {
		return s.noteAgent(ctx, t, false)
	}
	if t.State != domain.Done {
		return s.reviewStarted(ctx, t)
	}
	next, rows, err := s.reopenOnInput(ctx, e, t)
	if err != nil || len(rows) == 0 {
		return decision{task: t}, err
	}
	return decision{task: next, rows: rows}, nil
}

// workWakes is the working report a waiting task takes as a wake: an idle thread's task that holds its slot runs again,
// and a task that gave up its slot asks for it again. It is false for any other task.
func (e env) workWakes(t domain.Task) (decision, bool, error) {
	switch {
	case t.GaveUpSlot():
		return e.askedByItself(t), true, nil
	case t.State == domain.Waiting && t.Awaits == domain.AwaitsIdle:
		d, err := e.run(t, op{signal: domain.Steered, reason: domain.ReasonWorking})
		return d, true, err
	}
	return decision{}, false, nil
}

// reopenOnInput moves a done task to running when, inside its keep window, a teammate sent it input since it was done,
// which its agent is now working on. Its rows are none when the task stays as it is. A publish or a turn's end heard
// on such a task reopens it too: the watch can miss a short turn's working line, as it reads the session only on its
// events, and the agent's work on the input then shows only once the turn is over.
func (s *Service) reopenOnInput(ctx context.Context, e env, t domain.Task) (domain.Task, []row, error) {
	if t.State != domain.Done {
		return t, nil, nil
	}
	newer, err := s.newerRun(ctx, t)
	if err != nil || !t.Kept(e.now, newer) {
		return t, nil, err
	}
	pending, err := s.inputPending(ctx, t)
	if err != nil || !pending {
		return t, nil, err
	}
	next, rows, err := e.move(t, domain.Steered, reasonSomeoneTyped)
	if err != nil {
		return t, nil, err
	}
	return next, rows, nil
}

const reasonSomeoneTyped = "someone else typed"

// carryOn runs a done task inside its keep window again, before its machine wakes its Boxes and types the line.
func (s *Service) carryOn(ctx context.Context, e env, t domain.Task) (decision, error) {
	newer, err := s.newerRun(ctx, t)
	if err != nil || !t.Kept(e.now, newer) {
		return decision{task: t}, err
	}
	next, rows, err := e.move(t, domain.Steered, reasonSomeoneTyped)
	return e.awaitTurn(decision{task: next, rows: rows}, err)
}

// stuck tells a running task past its time at a terminal prompt before its deadline, which fails on its own reason.
func stuck(t domain.Task, now time.Time) bool {
	return !t.StuckUntil.IsZero() && !now.Before(t.StuckUntil) && (t.Deadline.IsZero() || now.Before(t.Deadline))
}

// stuck fails a task whose agent sat at a terminal prompt past its time, with the screen, unless the prompt is gone or
// someone can be told of it by now, when the task waits on as one a person started does.
func (s *Service) stuck(ctx context.Context, e env, t domain.Task) (decision, error) {
	told, err := e.told(ctx, t)
	if err != nil {
		return decision{}, err
	}
	screen, held, err := CurrentBlock(ctx, s.store, t.ID)
	if err != nil {
		return decision{}, err
	}
	if told || !held {
		t.StuckUntil = time.Time{}
		return decision{task: t, write: true}, nil
	}
	return e.run(t, op{signal: domain.TimeLimit, settled: []domain.State{domain.Failed}, reason: domain.StuckFailure(screen)})
}
