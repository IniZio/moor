package web

import (
	"encoding/json"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// boxPhases are the notes a Box start writes. Once the task has a Box row they belong to the Box under Agent.
var boxPhases = map[string]bool{
	domain.PhaseWarm: true, domain.PhaseBox: true, domain.PhaseSetup: true, domain.PhaseSetupRunning: true, domain.PhaseSetupFailed: true,
	domain.PhasePulling: true, domain.PhasePulled: true, domain.PhaseStarted: true, domain.PhaseCheckout: true,
}

// boxTimeline is what the Box rows and the notes after the first of them say. starting is when the latest start
// began and at when the latest row was written, with its detail.
type boxTimeline struct {
	seen     bool
	starting time.Time
	at       time.Time
	detail   string
	// startedFor is the command that started the latest start, as the desk named it.
	startedFor string
	notes      map[string]note
	pulls      []pull
}

func (b *boxTimeline) row(r domain.EventRow) {
	var d domain.BoxData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	b.seen = true
	if d.State == domain.BoxStarting {
		b.starting, b.startedFor = r.At, d.Detail
	}
	b.at, b.detail = r.At, d.Detail
}

var boxMarks = map[domain.BoxState]domain.StateGroup{
	domain.BoxStarting: domain.GroupRunning, domain.BoxReady: domain.GroupDone,
	domain.BoxFailed: domain.GroupFailed, domain.BoxStopped: domain.GroupCancelled,
}

// boxSteps are the rows Agent shows for the task's Box: one line for its state with the warm state it started from,
// the images its start pulled, and its setup line. A task that never started a Box has none.
func boxSteps(rows []domain.EventRow, tl *timeline, partMark domain.StateGroup, now time.Time) []stepView {
	state, ok := domain.BoxStateOf(rows)
	if !ok {
		return nil
	}
	b := tl.box
	line := stepView{Name: boxLine(state, b), Mark: boxMarks[state], Log: warmLines(b.notes)}
	if b.startedFor != "" {
		line.Log = append([]string{"Box started for: " + b.startedFor}, line.Log...)
	}
	if state == domain.BoxStarting {
		line.Dur = lasted(b.starting, now)
	}
	out := []stepView{line}
	for _, p := range b.pulls {
		mark := domain.GroupDone
		if p.ended.IsZero() {
			mark = partMark
		}
		out = append(out, stepView{Name: "Pull " + p.image, Mark: mark, Log: pullLines(p)})
	}
	begin := orTime(b.notes[domain.PhaseBox].at, b.starting)
	if done, ok := b.notes[domain.PhaseSetup]; ok {
		out = append(out, stepView{Name: setupStepName, Mark: domain.GroupDone, Dur: lasted(begin, done.at), Log: lines(done.detail)})
	} else if failed, ok := b.notes[domain.PhaseSetupFailed]; ok {
		out = append(out, stepView{Name: setupStepName, Mark: domain.GroupFailed, Dur: lasted(begin, failed.at), Log: lines(failed.detail)})
	} else if live, ok := b.notes[domain.PhaseSetupRunning]; ok {
		out = append(out, stepView{Name: setupStepName, Mark: partMark, Dur: lasted(begin, now), Log: lines(live.detail)})
	}
	return out
}

func boxLine(s domain.BoxState, b boxTimeline) string {
	switch s {
	case domain.BoxStarting:
		return "Box starting"
	case domain.BoxFailed:
		return "Box start failed: " + b.detail
	case domain.BoxStopped:
		return "Box stopped"
	case domain.BoxReady:
	}
	if b.starting.IsZero() {
		return "Box ready"
	}
	return "Box ready after " + lasted(b.starting, b.at)
}
