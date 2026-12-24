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
// With no live machine the wait is WaitOf's: draining, reconnecting or no machine. A live machine with no room says
// nothing, and nor does one that would start the task, which leaves no wait at all. Of the others, a machine that can
// never take the task is left out while another can. Among the rest the first kind in heldKinds wins, and when every
// machine was left out, the first in neverKinds. The wait merges the verdicts of that kind, machines and tasks in id order.
func QueuedWait(ms []Machine, now time.Time, id TaskID, slots int, place func(Machine) Placement) Wait {
	live := slices.DeleteFunc(slices.Clone(ms), func(m Machine) bool { return !m.Live(now) })
	if len(live) == 0 {
		return WaitOf(ms, now)
	}
	slices.SortFunc(live, func(a, b Machine) int { return cmp.Compare(a.ID, b.ID) })
	var says []said
	unknown := false
	for _, m := range live {
		if m.Room == nil {
			unknown = true
			continue
		}
		v, waits := place(m).Waits[id]
		if !waits {
			return Wait{}
		}
		says = append(says, said{m.ID, v})
	}
	rest := slices.DeleteFunc(slices.Clone(says), func(s said) bool { return slices.Contains(neverKinds, s.v.Kind) })
	kinds, from := neverKinds, says
	if len(rest) > 0 || unknown {
		kinds, from = heldKinds, rest
	}
	for _, k := range kinds {
		if w, ok := merged(k, from, slots); ok {
			if k == WaitUpdating {
				w.Busy = machinesSaying(from, WaitSlotsTaken)
			}
			return w
		}
	}
	return Wait{}
}

func machinesSaying(says []said, kind WaitKind) []RunnerID {
	var out []RunnerID
	for _, s := range says {
		if s.v.Kind == kind {
			out = append(out, s.machine)
		}
	}
	return out
}

// merged is the wait of kind k from the verdicts of that kind, in machine id order, and false when none says it.
func merged(k WaitKind, says []said, slots int) (Wait, bool) {
	var of []said
	for _, s := range says {
		if s.v.Kind == k {
			of = append(of, s)
		}
	}
	if len(of) == 0 {
		return Wait{}, false
	}
	w := Wait{Kind: k}
	var tasks []TaskID
	var details []string
	for _, s := range of {
		w.Machines = append(w.Machines, s.machine)
		for _, t := range s.v.Tasks {
			if !slices.Contains(tasks, t) {
				tasks = append(tasks, t)
			}
		}
		details = append(details, s.v.Detail)
	}
	slices.SortFunc(tasks, cmpTaskID)
	switch k {
	case WaitSlotsTaken:
		w.Busy, w.Machines, w.Holders = w.Machines, nil, tasks
	case WaitBehindQueued:
		w.Machines, w.Tasks = nil, tasks
		w.First = QueuedTask{ID: tasks[0], Slots: slotsBehind(of, tasks[0])}
	case WaitBehindWake:
		w.Machines, w.Tasks = nil, tasks
	case WaitMachineSmall:
		w.Slots = slots
	case WaitOtherMachine:
		w.Machines = nil
		for _, s := range of {
			if !slices.Contains(w.Machines, s.v.Machine) {
				w.Machines = append(w.Machines, s.v.Machine)
			}
		}
		slices.Sort(w.Machines)
	case WaitRunnerOld:
		w.Detail = strings.Join(details, " ")
	case WaitUpdating, WaitHostShort, WaitDraining:
	}
	return w, true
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
