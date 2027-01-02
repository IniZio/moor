package domain

import "time"

// WaitKind is what a waiting task waits for.
type WaitKind string

const (
	// WaitNoMachine is no machine linked: none is online, or none is enrolled.
	WaitNoMachine WaitKind = "no_machine"
	// WaitReconnecting is no machine linked while one that can link again was heard within ReconnectWindow, as while the
	// portal rolls out. Machines holds the one heard last.
	WaitReconnecting WaitKind = "reconnecting"
	// WaitSlotsTaken is every linked machine busy with other tasks.
	WaitSlotsTaken WaitKind = "slots_taken"
	// WaitDraining is machines that are all draining, so none takes a new task.
	WaitDraining WaitKind = "draining"
	// WaitUpdating is every linked machine updating its runner.
	WaitUpdating WaitKind = "updating"
	// WaitModelLimit is a running task whose model host answered that its usage limit is reached.
	WaitModelLimit WaitKind = "model_limit"
	// WaitPerson is a running task whose agent shows a dialog or a prompt only a person can answer.
	WaitPerson WaitKind = "needs_person"
	// WaitBehindRun is a task that another task started, queued while an older run of its saved task lives on its repository.
	WaitBehindRun WaitKind = "behind_run"
	// WaitStarted is a task that waits for the tasks it started to end, then for a free slot to carry on.
	WaitStartedTasks WaitKind = "started_tasks"
	// WaitSlotBack is a task a person answered after it gave up its slot, which waits for a free one to carry on.
	WaitSlotBack WaitKind = "slot_back"
	// WaitBoxSlot is a running task whose first Box waits for a free slot of its host.
	WaitBoxSlot WaitKind = "box_slot"
	// WaitHostShort is no linked machine able to take the task, and at least one holding it back as its host is short
	// of memory or processors.
	WaitHostShort WaitKind = "host_short"
	// WaitBehindQueued is a task that waits for slots on a machine that has them free, because an earlier queued task that
	// holds more of them goes first. Wait.First is that task.
	WaitBehindQueued WaitKind = "behind_queued"
	// WaitMachineSmall is a task that holds more slots than a machine has.
	WaitMachineSmall WaitKind = "machine_small"
	// WaitOtherMachine is a task that may start on one machine alone, offered to another or while that one is not linked.
	WaitOtherMachine WaitKind = "other_machine"
	// WaitRunnerOld is a task that needs more than a machine's runner can do.
	WaitRunnerOld WaitKind = "runner_old"
	// WaitInBox is a queued task started in a held Box, which waits for that Box: for the task working in it, or for its making.
	WaitInBox WaitKind = "in_box"
	// WaitBehindWake is a task behind a task on the machine that carries on first, once its slots fit.
	WaitBehindWake WaitKind = "behind_wake"
)

// Wait says why a waiting task is not placed. Kind is empty when nothing holds it back, such as a linked machine
// that is idle and takes it on the next placement. Busy lists the machines whose slots are taken, and Holders the
// tasks on them, which the caller reads from the store. Machines are those an update holds, those whose host is
// short of something, or the one machine a reconnecting wait names, and Until is when a
// model limit ends, zero when the host gave no time. First is the queued task that goes first, for a wait behind one.
type Wait struct {
	Kind     WaitKind
	Busy     []RunnerID
	Holders  []TaskID
	Boxes    []BoxHolder
	Machines []RunnerID
	Until    time.Time
	First    QueuedTask
	// Tasks are the queued tasks, or those that wake first, a wait behind a task names. Slots is what the task holds, for a
	// wait on machines too small for it, and Detail what a wait on an old runner says of it.
	Tasks  []TaskID
	Slots  int
	Detail string
	// Only is the one host the task may start on, and Why the reason, both empty for a task any host takes.
	Only RunnerID
	Why  HostWhy
}

// unlinkedWait is the wait when no machine is linked: for the machine that can link again and was heard last, within
// ReconnectWindow of now, else for any machine. A machine can link again while it is offline: enrolled, not revoked,
// not draining.
func unlinkedWait(ms []Machine, now time.Time) Wait {
	var last Machine
	for _, m := range ms {
		if m.State(now) == MachineOffline && now.Sub(m.HeardAt) <= ReconnectWindow && m.HeardAt.After(last.HeardAt) {
			last = m
		}
	}
	if last.ID == "" {
		return Wait{Kind: WaitNoMachine}
	}
	return Wait{Kind: WaitReconnecting, Machines: []RunnerID{last.ID}}
}
