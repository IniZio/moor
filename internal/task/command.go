package task

import (
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// commandHeard takes what a runner told of a Box command that outlived its call. A running one keeps a waiting task's
// slot past its turn's end, and an end starts the park clock again once no command runs. An end heard while the agent
// is in no turn, as the task waits with its slot or idles before it is done, is owed to the agent as one line. A repeat
// changes nothing, so the same end heard twice, or on two replicas, is owed once. A running line of a task whose Boxes
// moor stopped is a stale one, and changes nothing.
func (e env) commandHeard(t domain.Task, r Report) (decision, error) {
	c := r.Command
	if t.State != domain.Running && t.State != domain.Waiting || c.Phase == domain.CommandRunning && !t.BoxesRun() {
		return decision{task: t}, nil
	}
	c.Run, c.Owed = t.Run, c.Ended() && outOfTurn(t)
	next, changed := t.HeardCommand(c)
	if !changed {
		return decision{task: t}, nil
	}
	return decision{task: e.parkClock(t, next), write: true}, nil
}

// commandsLost marks each running command of a task lost, as the link to its runner dropped, and starts its park clock:
// a lost command holds nothing until its runner says it runs.
func (e env) commandsLost(t domain.Task, _ Report) (decision, error) {
	next, lost := t.CommandsLost()
	if !lost {
		return decision{task: t}, nil
	}
	return decision{task: e.parkClock(t, next), write: true}, nil
}

// commandTold records that the line of a command's end went out, with the row that says so.
func (e env) commandTold(t domain.Task, r Report) (decision, error) {
	c := r.Command
	c.Run = t.Run
	next, owed := t.CommandTold(c)
	if !owed {
		return decision{task: t}, nil
	}
	return decision{task: next, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, c.LineID())}}}}, nil
}

// outOfTurn tells a task whose agent is in no turn: one that waits with its slot, and one that runs with its idle time
// set, as a free prompt whose turn ended does.
func outOfTurn(t domain.Task) bool {
	return t.State == domain.Waiting && t.Awaits.HoldsSlot() || t.State == domain.Running && !t.IdleUntil.IsZero()
}

// parkClock is next, whose commands changed from was's, with its idle clock started again once its last running command
// ended: a waiting task parks ParkAfter after the later of its turn's end and that end, and a free prompt is done IdleDone
// after it.
func (e env) parkClock(was, next domain.Task) domain.Task {
	if !was.CommandRuns() || next.CommandRuns() || next.IdleUntil.IsZero() {
		return next
	}
	switch {
	case next.State == domain.Waiting:
		next.IdleUntil = later(next.IdleUntil, e.now.Add(domain.ParkAfter))
	case next.State == domain.Running && e.flow(next) != domain.Threaded:
		next.IdleUntil = later(next.IdleUntil, e.now.Add(domain.IdleDone))
	}
	return next
}

// cut is t whose run's deadline stops a command that still runs: the command is cut, with the note that says so.
func (e env) cut(t domain.Task) (domain.Task, row) {
	return t.CommandsCut(), row{domain.KindNote, domain.NoteData{Text: domain.CutNote(e.cfg.TimeLimit)}}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// selfWakes are the reasons a task runs again with no person's input: a turn its agent began by itself, and the end of
// the tasks its agent started. They leave the run's deadline as it was.
var selfWakes = map[string]bool{domain.ReasonWorking: true, domain.ReasonBeganByItselfSlotBack: true, domain.ReasonStartsEnded: true}
