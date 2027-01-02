package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Live tells whether a replica holds m's link and heard the runner within LinkFresh, so the room its link stored is
// current. A draining machine can be live.
func (m Machine) Live(now time.Time) bool {
	switch m.State(now) {
	case MachineLinked:
		return true
	case MachineDraining:
		return m.Holder != "" && now.Sub(m.HeardAt) <= LinkFresh
	case MachineJoining, MachineOffline, MachineRevoked:
	}
	return false
}

// neverKinds are the verdicts of a machine that cannot take the task however its slots free, in the order the first
// wins when every live machine says one.
var neverKinds = []WaitKind{WaitRunnerOld, WaitMachineSmall, WaitOtherMachine}

// heldKinds are the verdicts of a machine that takes the task later, in the order the first wins.
var heldKinds = []WaitKind{WaitUpdating, WaitHostShort, WaitBehindQueued, WaitBehindWake, WaitSlotsTaken, WaitDraining}

// said is what one live machine says of the task.
type said struct {
	machine RunnerID
	v       PlaceVerdict
}

// QueuedWait is why the queued task id of slots slots waits, from what each live machine says of it. place gives the
// placement of the queue on machine m, read on the room its link stored, and is asked for a live machine that has one. A
// task that no verdict names is one the machine would start. A run of its saved task ahead of it is the caller's to ask
// first, as it is no machine's.
//
// With no live machine the wait is noLiveWait's: draining, reconnecting or no machine. A live machine with no room says
// nothing, and nor does one that would start the task, which leaves no wait at all. Of the others, a machine that can
// never take the task is left out while another can. Among the rest the first kind in heldKinds wins, and when every
// machine was left out, the first in neverKinds. The wait merges the verdicts of that kind, machines and tasks in id order.
func QueuedWait(ms []Machine, now time.Time, id TaskID, slots int, place func(Machine) Placement) Wait {
	live := slices.DeleteFunc(slices.Clone(ms), func(m Machine) bool { return !m.Live(now) })
	if len(live) == 0 {
		return noLiveWait(ms, now)
	}
	slices.SortFunc(live, func(a, b Machine) int { return cmp.Compare(a.ID, b.ID) })
	says, unknown, starts := sayings(live, id, place)
	if starts {
		return Wait{}
	}
	rest := slices.DeleteFunc(slices.Clone(says), func(s said) bool { return slices.Contains(neverKinds, s.v.Kind) })
	kinds, from := neverKinds, says
	if len(rest) > 0 || unknown {
		kinds, from = heldKinds, rest
	}
	for _, k := range kinds {
		if w, ok := merged(k, from, slots); ok {
			return w
		}
	}
	return Wait{}
}

// QueuedWait is the wait of the queued task t among ms: for the one host it may start on, when there is one, as that host
// alone says it, and else as the function QueuedWait says.
func (t Task) QueuedWait(ms []Machine, now time.Time, place func(Machine) Placement) Wait {
	only, why := t.WantedHost(DefaultHost(ms))
	if only == "" {
		return QueuedWait(ms, now, t.ID, t.Slots(), place)
	}
	ms = slices.DeleteFunc(slices.Clone(ms), func(m Machine) bool { return m.ID != only })
	w := QueuedWait(ms, now, t.ID, t.Slots(), place)
	if w.Kind == "" {
		return w
	}
	if w.Kind == WaitNoMachine {
		w = Wait{Kind: WaitOtherMachine, Machines: []RunnerID{only}}
	}
	w.Only, w.Why = only, why
	return w
}

// noLiveWait is the wait when no machine is live: draining when any machine drains, else unlinkedWait's.
func noLiveWait(ms []Machine, now time.Time) Wait {
	for _, m := range ms {
		if m.State(now) == MachineDraining {
			return Wait{Kind: WaitDraining}
		}
	}
	return unlinkedWait(ms, now)
}

// sayings is what each live machine of live that has a room says of the task id, whether one has none, and whether one
// would start it.
func sayings(live []Machine, id TaskID, place func(Machine) Placement) (says []said, unknown, starts bool) {
	for _, m := range live {
		if m.Room == nil {
			unknown = true
			continue
		}
		v, waits := place(m).Waits[id]
		if !waits {
			return nil, unknown, true
		}
		says = append(says, said{m.ID, v})
	}
	return says, unknown, false
}

func machinesSaying(says []said) []RunnerID {
	var out []RunnerID
	for _, s := range says {
		out = append(out, s.machine)
	}
	return out
}

func sayingKind(says []said, kind WaitKind) []said {
	return slices.DeleteFunc(slices.Clone(says), func(s said) bool { return s.v.Kind != kind })
}

// shaped gives the wait of a kind the fields its words read, from the verdicts of that kind and, for an update, of all.
var shaped = map[WaitKind]func(w *Wait, of, all []said, slots int){
	WaitUpdating: func(w *Wait, _, all []said, _ int) { w.Busy = machinesSaying(sayingKind(all, WaitSlotsTaken)) },
	WaitSlotsTaken: func(w *Wait, of, _ []said, _ int) {
		w.Busy, w.Machines, w.Holders, w.Boxes = machinesSaying(of), nil, tasksOf(of), boxesOf(of)
	},
	WaitBehindQueued: func(w *Wait, of, _ []said, _ int) {
		tasks := tasksOf(of)
		w.Machines, w.Tasks, w.First = nil, tasks, QueuedTask{ID: tasks[0], Slots: slotsBehind(of, tasks[0])}
	},
	WaitBehindWake:   func(w *Wait, of, _ []said, _ int) { w.Machines, w.Tasks = nil, tasksOf(of) },
	WaitMachineSmall: func(w *Wait, _, _ []said, slots int) { w.Slots = slots },
	WaitOtherMachine: func(w *Wait, of, _ []said, _ int) {
		w.Machines = nil
		for _, s := range of {
			if !slices.Contains(w.Machines, s.v.Machine) {
				w.Machines = append(w.Machines, s.v.Machine)
			}
		}
		slices.Sort(w.Machines)
	},
	WaitRunnerOld: func(w *Wait, of, _ []said, _ int) {
		details := make([]string, len(of))
		for i, s := range of {
			details[i] = s.v.Detail
		}
		w.Detail = strings.Join(details, " ")
	},
}

// merged is the wait of kind k from the verdicts of that kind among says, in machine id order, and false when none says it.
func merged(k WaitKind, says []said, slots int) (Wait, bool) {
	of := sayingKind(says, k)
	if len(of) == 0 {
		return Wait{}, false
	}
	w := Wait{Kind: k, Machines: machinesSaying(of)}
	if shape := shaped[k]; shape != nil {
		shape(&w, of, says, slots)
	}
	return w, true
}

// boxesOf is the held Boxes the verdicts name, by machine and each once.
func boxesOf(says []said) []BoxHolder {
	var out []BoxHolder
	for _, s := range says {
		for _, b := range s.v.Boxes {
			if !slices.Contains(out, b) {
				out = append(out, b)
			}
		}
	}
	return out
}

// tasksOf is the tasks the verdicts name, in id order and each once.
func tasksOf(says []said) []TaskID {
	var tasks []TaskID
	for _, s := range says {
		for _, t := range s.v.Tasks {
			if !slices.Contains(tasks, t) {
				tasks = append(tasks, t)
			}
		}
	}
	slices.SortFunc(tasks, cmpTaskID)
	return tasks
}

// slotsBehind is the slots of task id, as the first machine whose verdict names it says.
func slotsBehind(says []said, id TaskID) int {
	for _, s := range says {
		if slices.Contains(s.v.Tasks, id) {
			return s.v.Slots
		}
	}
	return 0
}

// cmpTaskID orders ids as numbers when they are, and as text otherwise.
func cmpTaskID(a, b TaskID) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}
