package task

import (
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// commandHeard takes what a runner told of a Box command that outlived its call. A running one keeps a waiting task's
// slot past its turn's end, and an end starts the park clock again once no command runs. An end heard while the task
// waits with its slot, so its agent is in no turn, is owed to the agent as one line. A repeat changes nothing, so the
// same end heard twice, or on two replicas, is owed once.
func (e env) commandHeard(t domain.Task, r Report) (decision, error) {
	if t.State != domain.Running && t.State != domain.Waiting {
		return decision{task: t}, nil
	}
	c := r.Command
	c.Run, c.Owed = t.Run, c.Ended() && t.State == domain.Waiting && t.Awaits.HoldsSlot()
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

// parkClock is next, whose commands changed from was's, with its park clock started again once its last running command
// ended: a task parks ParkAfter after the later of its turn's end and that end.
func (e env) parkClock(was, next domain.Task) domain.Task {
	if was.CommandRuns() && !next.CommandRuns() && next.State == domain.Waiting && !next.IdleUntil.IsZero() {
		next.IdleUntil = later(next.IdleUntil, e.now.Add(domain.ParkAfter))
	}
	return next
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// selfWakes are the reasons a task runs on a turn its agent began by itself, which leave the run's deadline as it was.
var selfWakes = map[string]bool{domain.ReasonWorking: true, domain.ReasonBeganByItselfSlotBack: true}
