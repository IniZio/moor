package domain

import "errors"

var (
	ErrNotFound     = errors.New("not found")
	ErrStaleVersion = errors.New("stale task version")
	// ErrExists is a create that hit the task id or the event key of another task.
	ErrExists = errors.New("already exists")
	// ErrUnreadableSecret is a stored secret the key in hand does not open, as after the key changed.
	ErrUnreadableSecret = errors.New("the stored value does not open")
)

// TaskWrite is one atomic write of a task, its new events and at most one new result version.
//
// Task.Version is the version the writer loaded, zero for a create. The store refuses a stale
// one with ErrStaleVersion and keeps Version+1. Task.LastSeq is the seq of the last event.
type TaskWrite struct {
	Task   Task
	Create bool
	Events []EventRow
	Result *ResultVersion
	// Page is the result page of Result, stored with it. Empty when Result is nil or the page lives elsewhere.
	Page []byte
	// Withdraw lists earlier versions Result takes back: each is marked withdrawn by Result and its page deleted. A
	// version already withdrawn keeps its first withdrawal.
	Withdraw []Withdrawal
	// Included are the versions of the tables Result's page includes, numbered after it and stored in the same write, so
	// no reader finds the page without them. Each has no page of its own and withdraws nothing.
	Included []ResultVersion
	// Spec is the task's own spec, written as its version 1 with a new task.
	Spec *TaskSpecWrite
	// TakesThreadOf is the task whose chat thread a created task takes over, in the same write: the thread's later lines
	// and replies are its. Empty for a task that takes none.
	TakesThreadOf TaskID
}
