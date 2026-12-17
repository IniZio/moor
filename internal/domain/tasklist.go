package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// StateGroup is one of the five marks the portal shows for a task: its states are grouped under them.
type StateGroup string

const (
	GroupQueued    StateGroup = "queued"
	GroupRunning   StateGroup = "running"
	GroupDone      StateGroup = "done"
	GroupFailed    StateGroup = "failed"
	GroupCancelled StateGroup = "cancelled"
)

// StateGroups lists the groups in the order the portal shows them.
var StateGroups = []StateGroup{GroupQueued, GroupRunning, GroupDone, GroupFailed, GroupCancelled}

var groupOf = map[State]StateGroup{
	Queued: GroupQueued, Starting: GroupRunning, Running: GroupRunning, Waiting: GroupRunning, Delivering: GroupRunning,
	Done: GroupDone, Failed: GroupFailed, Unanswered: GroupFailed, Cancelled: GroupCancelled, Superseded: GroupCancelled,
}

// Group is the mark a task in state s shows. A state with no group, which a stored task never has, is queued.
func (s State) Group() StateGroup {
	if g, ok := groupOf[s]; ok {
		return g
	}
	return GroupQueued
}

// States lists the task states under the group.
func (g StateGroup) States() []State {
	var out []State
	for s := Queued; s <= Cancelled; s++ {
		if s.Group() == g {
			out = append(out, s)
		}
	}
	return out
}

func ParseStateGroup(text string) (StateGroup, error) {
	for _, g := range StateGroups {
		if string(g) == text {
			return g, nil
		}
	}
	return "", fmt.Errorf("%w group: %q", ErrUnknownState, text)
}

// EventStarterPrefix starts the StartedBy of a task that an event started with nobody running it by hand.
const EventStarterPrefix = "event:"

// RepoTaskCount is how many tasks a repository had, and how many of them still hold or wait for a slot.
type RepoTaskCount struct {
	Repo  Repo
	Total int
	Live  int
}

// TaskFilter narrows a list of tasks, and every field that is left empty narrows nothing. Spec and FromPrompt
// choose a saved task or the tasks started from a prompt.
type TaskFilter struct {
	Spec SpecName
	// FromPrompt keeps the tasks a person started from a plain prompt, which have no spec.
	FromPrompt bool
	StartedBy  Person
	Group      StateGroup
	// Text keeps the tasks whose title, repository or person holds it, ignoring case.
	Text string
	// Limit is the most tasks to list, newest first. Zero means 200.
	Limit int
	// Before starts the list after the task its cursor names, so a page holds the tasks older than the last one the
	// page before it listed. Zero starts at the newest.
	Before TaskCursor
	// ForYou asks for the tasks of what waits on the person in their Inbox, which the portal reads and names in IDs.
	ForYou bool
	// IDs keeps the tasks of these numbers, and every task when nil.
	IDs []TaskID
	// Sight keeps the tasks of the repositories it sees, and every task when left zero.
	Sight Sight
	// LatestOfSpec keeps, of each saved task, only its newest task that Sight sees, and drops the tasks with no spec.
	LatestOfSpec bool
}

// TaskListing is a task in a list. ReplacedBy names the task that took over a superseded one.
type TaskListing struct {
	Task       Task
	ReplacedBy TaskID
	Outputs    []Output
	// Result is the gist of the newest result page the task published.
	Result ResultGist
	// Page is the newest result version the task published, and zero when it published none.
	Page int
	// Raised is the counts line of the rows of that page a person must see, empty when it has none.
	Raised string
}

// TaskList is the newest tasks that match a filter. More is true when others matched but did not fit, and Next then
// is the cursor of the page after this one. Total is how many tasks match, before the cursor and the limit cut them.
type TaskList struct {
	Items []TaskListing
	More  bool
	Next  TaskCursor
	Total int
}

// TaskCursor is a place in the list's order, which is newest first with a tie in time broken by the length of the
// number and then the number: the time and number of a task. A page that starts after a cursor holds the tasks that
// sort after it, so a task that starts meanwhile is newest and changes no page that follows.
type TaskCursor struct {
	At time.Time
	ID TaskID
}

func (c TaskCursor) IsZero() bool { return c.ID == "" }

// String is the cursor as a query value, the time in microseconds, a dot and the number.
func (c TaskCursor) String() string {
	if c.IsZero() {
		return ""
	}
	return strconv.FormatInt(c.At.UnixMicro(), 10) + "." + string(c.ID)
}

var ErrBadCursor = errors.New("not a task cursor")

// ParseTaskCursor reads what String wrote, and the zero cursor from empty text.
func ParseTaskCursor(s string) (TaskCursor, error) {
	if s == "" {
		return TaskCursor{}, nil
	}
	micros, id, ok := strings.Cut(s, ".")
	n, err := strconv.ParseInt(micros, 10, 64)
	if !ok || err != nil || id == "" || len(id) > 200 {
		return TaskCursor{}, fmt.Errorf("%w: %q", ErrBadCursor, s)
	}
	return TaskCursor{At: time.UnixMicro(n).UTC(), ID: TaskID(id)}, nil
}
