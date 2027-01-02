package web

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// boxPhases are the notes a Box start writes. Once the task has a Box row they belong to the Box under Agent.
var boxPhases = map[string]bool{
	domain.PhaseWarm: true, domain.PhaseBox: true, domain.PhaseSetup: true, domain.PhaseSetupRunning: true, domain.PhaseSetupFailed: true,
	domain.PhasePulling: true, domain.PhasePulled: true, domain.PhaseStarted: true, domain.PhaseCheckout: true, domain.PhaseMemory: true,
	domain.PhaseMoved: true, domain.PhaseOutOfMemory: true, domain.PhaseDisk: true,
}

// boxTimelines are the timelines of a task's Boxes by name. A note after the first Box row belongs to the Box whose
// start came last: Boxes start one after another, and each start's notes follow its starting row.
type boxTimelines struct {
	byName map[domain.BoxName]*boxTimeline
	latest *boxTimeline
}

func (bs *boxTimelines) row(r domain.EventRow) {
	var d domain.BoxData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	name, err := domain.ParseBoxName(d.Name)
	if err != nil {
		return
	}
	b := bs.of(name)
	b.row(d, r.At)
	if d.State == domain.BoxStarting || bs.latest == nil {
		bs.latest = b
	}
}

// hand keeps a change of hands on a Box's screen, under the Box it names.
func (bs *boxTimelines) hand(r domain.EventRow) {
	var d domain.ScreenData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	b := bs.of(d.Box)
	b.hands = append(b.hands, screenTurn{kind: r.Kind, by: d.By, why: d.Why, at: r.At})
}

func (bs *boxTimelines) of(name domain.BoxName) *boxTimeline {
	if bs.byName == nil {
		bs.byName = map[domain.BoxName]*boxTimeline{}
	}
	b := bs.byName[name]
	if b == nil {
		b = &boxTimeline{notes: map[string]note{}}
		bs.byName[name] = b
	}
	return b
}

// boxTimeline is what one Box's rows and the notes of its starts say. starting is when the latest start began and at
// when the latest row was written, with its detail.
type boxTimeline struct {
	starting time.Time
	at       time.Time
	detail   string
	// startedFor is the command that started the latest start, as the desk named it.
	startedFor string
	notes      map[string]note
	pulls      []pull
	// hands are the changes of hands on the Box's screen, in order.
	hands []screenTurn
}

// screenTurn is one change of hands on a Box's screen: who, which way and when.
type screenTurn struct {
	kind domain.EventKind
	by   domain.Person
	why  string
	at   time.Time
}

func (h screenTurn) line(names personNames, box domain.BoxName) string {
	line := names.label(h.by) + screenWords[h.kind] + string(box)
	if h.why != "" {
		line += ": " + h.why
	}
	return line
}

// screenWords say which way the screen changed hands, between the person's name and the Box's.
var screenWords = map[domain.EventKind]string{
	domain.KindScreenTaken:    " took over the screen of Box ",
	domain.KindScreenReturned: " handed back the screen of Box ",
}

func (b *boxTimeline) row(d domain.BoxData, at time.Time) {
	if d.State == domain.BoxStarting {
		b.starting, b.startedFor = at, d.Detail
	}
	b.at, b.detail = at, d.Detail
}

var boxMarks = map[domain.BoxState]domain.StateGroup{
	domain.BoxStarting: domain.GroupRunning, domain.BoxReady: domain.GroupDone,
	domain.BoxFailed: domain.GroupFailed, domain.BoxStopped: domain.GroupCancelled, domain.BoxAsleep: domain.GroupQueued,
	domain.BoxQueued: domain.GroupQueued,
}

type boxView struct {
	Name  string
	Steps []stepView
}

// boxViews are the task's Boxes in the order it first asked for them. A task that never started a Box has none. A lone
// main is the Box; once there are more, each line leads with its Box's name.
func boxViews(rows []domain.EventRow, tl *timeline, partMark domain.StateGroup, now time.Time) []boxView {
	boxes := domain.BoxStatesOf(rows)
	out := make([]boxView, 0, len(boxes))
	for _, nb := range boxes {
		label := string(nb.Name) + " · "
		if len(boxes) == 1 && nb.Name == domain.MainBox {
			label = "Box "
		}
		b := tl.box.byName[nb.Name]
		if b == nil {
			b = &boxTimeline{notes: map[string]note{}}
		}
		steps := boxSteps(nb.State, label, *b, partMark, now)
		for _, h := range b.hands {
			steps = append(steps, stepView{Name: h.line(tl.names, nb.Name), Mark: domain.GroupDone, At: clockAt(h.at)})
		}
		out = append(out, boxView{Name: string(nb.Name), Steps: steps})
	}
	return out
}

// boxSteps are one Box's rows: one line for its state with the warm state it started from, the images its start
// pulled, and its setup line.
func boxSteps(state domain.BoxState, label string, b boxTimeline, partMark domain.StateGroup, now time.Time) []stepView {
	line := stepView{Name: boxLine(label, state, b), Mark: boxMarks[state], Log: slices.Concat(warmLines(b.notes), memoryLines(b.notes), movedLines(b.notes), oomLines(b.notes), diskLines(b.notes))}
	if b.startedFor != "" {
		line.Log = append([]string{"Box started for: " + b.startedFor}, line.Log...)
	}
	line.Log = append(line.Log, waitLog(state, b)...)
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

// waitLog is what an asleep or a queued Box waits for, as its last row says.
func waitLog(state domain.BoxState, b boxTimeline) []string {
	if b.detail == "" || state != domain.BoxAsleep && state != domain.BoxQueued {
		return nil
	}
	return []string{b.detail}
}

func boxLine(label string, s domain.BoxState, b boxTimeline) string {
	switch s {
	case domain.BoxStarting:
		return label + "starting"
	case domain.BoxFailed:
		return label + "start failed: " + b.detail
	case domain.BoxStopped:
		return label + "stopped"
	case domain.BoxAsleep:
		return label + "asleep: everything in it is kept"
	case domain.BoxQueued:
		return label + "waiting for a free slot of its host"
	case domain.BoxReady:
	}
	if b.starting.IsZero() {
		return label + "ready"
	}
	return label + "ready after " + lasted(b.starting, b.at)
}
