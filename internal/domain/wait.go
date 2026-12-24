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
	// WaitHostShort is no linked machine able to take the task, and at least one holding it back as its host is short
	// of memory or processors.
	WaitHostShort WaitKind = "host_short"
	// WaitBehindQueued is a task that waits for slots on a machine that has them free, because an earlier queued task that
	// holds more of them goes first. Wait.First is that task.
	WaitBehindQueued WaitKind = "behind_queued"
	// WaitMachineSmall is a task that holds more slots than a machine has.
	WaitMachineSmall WaitKind = "machine_small"
	// WaitOtherMachine is a Prepare task offered to a machine other than the one it prepares.
	WaitOtherMachine WaitKind = "other_machine"
	// WaitRunnerOld is a task that needs more than a machine's runner can do.
	WaitRunnerOld WaitKind = "runner_old"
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
	Machines []RunnerID
	Until    time.Time
	First    QueuedTask
	// Tasks are the queued tasks, or those that wake first, a wait behind a task names. Slots is what the task holds, for a
	// wait on machines too small for it, and Detail what a wait on an old runner says of it.
	Tasks  []TaskID
	Slots  int
	Detail string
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

// WaitOf reads the machines as the scheduler places on them: a task goes to a linked machine with a free slot whose
// host is short of nothing. A machine's slot count is known only to its own link, so a linked machine counts as busy
// while it runs any task, and a task waits only for slots when every linked machine does. A machine whose host is short
// takes no task, so when no machine can take one and any is short, the task waits for its host.
func WaitOf(ms []Machine, now time.Time) Wait {
	var busy, short []RunnerID
	linked, draining := 0, 0
	for _, m := range ms {
		switch m.State(now) {
		case MachineLinked:
			linked++
			if m.Short != (HostShort{}) {
				short = append(short, m.ID)
			} else if m.Running > 0 {
				busy = append(busy, m.ID)
			}
		case MachineDraining:
			draining++
		case MachineJoining, MachineOffline, MachineRevoked:
		}
	}
	switch {
	case linked == 0 && draining > 0:
		return Wait{Kind: WaitDraining}
	case linked == 0:
		return unlinkedWait(ms, now)
	case len(short) > 0 && len(busy)+len(short) == linked:
		return Wait{Kind: WaitHostShort, Machines: short}
	case len(busy) == linked:
		return Wait{Kind: WaitSlotsTaken, Busy: busy}
	}
	return Wait{}
}
