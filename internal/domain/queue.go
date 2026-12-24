package domain

// QueuedTask is one queued task with the slots it holds on a machine.
type QueuedTask struct {
	ID    TaskID
	Slots int
}

// CutQueue cuts a queue, oldest first, at the first task the free slots do not cover, since a task that holds more slots
// never waits behind a stream of tasks that hold fewer. Fit is the head the free slots cover, left is what remains of them
// after it, and end is the task that cut the queue, nil when none did.
func CutQueue(q []QueuedTask, free int) (fit []QueuedTask, left int, end *QueuedTask) {
	for i, t := range q {
		if t.Slots > free {
			return q[:i], free, &q[i]
		}
		free -= t.Slots
	}
	return q, free, nil
}

// AheadOf is the tasks before id in the queue, and false when id is not queued.
func AheadOf(q []QueuedTask, id TaskID) ([]QueuedTask, bool) {
	for i, t := range q {
		if t.ID == id {
			return q[:i], true
		}
	}
	return nil, false
}
