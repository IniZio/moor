package domain

import "time"

// WaitInQueue is the wait of the task id that holds slots slots, given the whole queue: QueuedWaitOf for the tasks ahead of
// it, and WaitOf for a task the queue does not hold.
func WaitInQueue(ms []Machine, queue []QueuedTask, id TaskID, slots int, now time.Time) Wait {
	ahead, ok := AheadOf(queue, id)
	if !ok {
		return WaitOf(ms, now)
	}
	return QueuedWaitOf(ms, ahead, slots, now)
}

// QueuedWaitOf is WaitOf for a queued task that holds slots slots, given the queued tasks ahead of it in queue order. A
// linked machine whose host is short of nothing and whose slot count is known has its free slots, those its tasks do not
// hold, taken in queue order by the tasks ahead as CutQueue cuts them. The task can start there when what is left covers
// it. When the walk ends on a task that does not fit and what is left still covers the task, it waits behind that task
// instead. Every other wait, and a machine whose slot count no link has said, reads as WaitOf reads it.
func QueuedWaitOf(ms []Machine, ahead []QueuedTask, slots int, now time.Time) Wait {
	base := WaitOf(ms, now)
	if base.Kind != WaitSlotsTaken && base.Kind != "" {
		return base
	}
	var first *QueuedTask
	for _, m := range ms {
		if m.State(now) != MachineLinked || m.Short != (HostShort{}) {
			continue
		}
		if m.Slots == 0 {
			if m.Running == 0 {
				return Wait{}
			}
			continue
		}
		_, left, end := CutQueue(ahead, m.Slots-m.Held)
		switch {
		case left < slots:
		case end == nil:
			return Wait{}
		case first == nil:
			first = end
		}
	}
	if first != nil {
		return Wait{Kind: WaitBehindQueued, First: *first}
	}
	return base
}
