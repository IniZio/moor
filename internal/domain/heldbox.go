package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrNotBoxOwner is an act on a held Box by anyone but the person who made it.
var ErrNotBoxOwner = errors.New("Only the person who made this Box can change it.") //nolint:staticcheck // a person reads it whole

// Box is a Box a person holds: made by its owner, kept until deleted, with at most one task working in it at a time.
type Box struct {
	ID    int64
	Key   TaskID // its Docker key, HeldBoxKey(ID)
	Owner Person
	Name  BoxName // one per owner
	Host  RunnerID
	// Repo is the repository the Box was made for, checked out and set up in it; the zero Repo for a Box made with none.
	Repo  Repo
	State HeldBoxState
	// Reason is why a failed Box failed, or why an asleep one could not wake, in words a person reads, or SleptByHand.
	Reason string
	Task   TaskID // the task working in it now, empty for none
	// SleepAfter is how long it runs with nothing working in it before it sleeps, zero for never.
	SleepAfter time.Duration
	// UsedAt is when a person's bytes last went into it, zero for never.
	UsedAt time.Time
	// Holds only rises: by one each time a task takes the Box and each time one gives it back.
	Holds int64
	// Notes are the newest of each of BoxNotes, by phase, and none for a phase it was never told.
	Notes     map[string]BoxNote
	CreatedAt time.Time
	ChangedAt time.Time
}

// DefaultSleepAfter is the sleep_after of a Box made without one, and MinSleepAfter and MaxSleepAfter the shortest and
// longest a person may set. Use is written at most once a minute, so a shorter one would sleep under a typing person.
const (
	DefaultSleepAfter = time.Hour
	MinSleepAfter     = 5 * time.Minute
	MaxSleepAfter     = 12 * time.Hour
)

// ErrSleepAfter is a sleep_after a Box does not take.
var ErrSleepAfter = errors.New("A Box sleeps after 5 minutes to 12 hours without use: send a duration such as \"90m\" or \"2h\", or \"never\".") //nolint:staticcheck // a person reads it whole

// ParseSleepAfter reads a sleep_after as a person types it: a duration from MinSleepAfter to MaxSleepAfter, or "0" or "never" for never.
func ParseSleepAfter(s string) (time.Duration, error) {
	if s == "never" || s == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < MinSleepAfter || d > MaxSleepAfter {
		return 0, ErrSleepAfter
	}
	return d, nil
}

// SleepAfterWords is d as ParseSleepAfter reads it back.
func SleepAfterWords(d time.Duration) string {
	if d == 0 {
		return "never"
	}
	s := strings.TrimSuffix(d.String(), "0s")
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// SleepsBy says whether the Box sleeps by itself at now: it runs with no task working in it, and its last use, or the
// time it began to run when that is later, is SleepAfter old.
func (b Box) SleepsBy(now time.Time) bool {
	if b.State != HeldBoxRunning || b.Task != "" || b.SleepAfter <= 0 {
		return false
	}
	last := b.ChangedAt
	if b.UsedAt.After(last) {
		last = b.UsedAt
	}
	return !now.Before(last.Add(b.SleepAfter))
}

// HeldBoxState is where a held Box is in its life.
type HeldBoxState string

const (
	HeldBoxCreating HeldBoxState = "creating"
	HeldBoxRunning  HeldBoxState = "running"
	HeldBoxAsleep   HeldBoxState = "asleep"
	HeldBoxStopped  HeldBoxState = "stopped"
	HeldBoxFailed   HeldBoxState = "failed"
	HeldBoxDeleted  HeldBoxState = "deleted"
)

// TakesSlot tells whether a Box in the state takes a slot of its host while no task works in it: one being made or
// running does, one asleep, stopped, failed or deleted does not.
func (s HeldBoxState) TakesSlot() bool { return s == HeldBoxCreating || s == HeldBoxRunning }

// Listed says whether by sees the Box in the Boxes list. Every signed-in person does; this is the one place that
// decides it, and the other answer, its owner alone, is by == b.Owner.
func (b Box) Listed(_ Person) bool { return b.State != HeldBoxDeleted }

// SleptByHand is the Reason of a held Box its owner put to sleep, which only a start or a task wakes, and every wake clears.
const SleptByHand = "put to sleep by its owner"

// ReachWakes says whether a person reaching into the asleep Box, by ssh or exec, wakes it: not when its owner put it to sleep.
func (b Box) ReachWakes() bool { return b.Reason != SleptByHand }

// BoxRefusal is why moor made no held Box, in words a person reads.
type BoxRefusal string

func (r BoxRefusal) Error() string { return string(r) }

// heldBoxPrefix starts the key of every held Box, which no task id or warm build has.
const heldBoxPrefix = "box-"

// HeldBoxKey is the Docker key of the held Box of id, which its containers' labels and names carry as a task's id.
func HeldBoxKey(id int64) TaskID { return TaskID(heldBoxPrefix + strconv.FormatInt(id, 10)) }

// HeldBoxID is the id a held Box's key names, false for a key that names none.
func HeldBoxID(key TaskID) (int64, bool) {
	rest, ok := strings.CutPrefix(string(key), heldBoxPrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

// IsHeldBox says whether key names a held Box rather than a task.
func IsHeldBox(key TaskID) bool { return strings.HasPrefix(string(key), heldBoxPrefix) }

// BoxAct is what a person does to a held Box.
type BoxAct string

const (
	ActStart  BoxAct = "start"
	ActSleep  BoxAct = "sleep"
	ActStop   BoxAct = "stop"
	ActDelete BoxAct = "delete"
	ActClaim  BoxAct = "claim"
	ActEnter  BoxAct = "enter"
	ActSpec   BoxAct = "change the lines of"
)

// Allows says whether by may do act to b: only its owner may, entering too while a task works in it, as a shell beside
// the task's GitHub credentials would outlive the task. A person refused entry has no sight of the Box at all.
func (b Box) Allows(by Person, act BoxAct) error {
	switch {
	case by == b.Owner:
		return nil
	case act == ActEnter:
		return fmt.Errorf("Box %s: %w", b.Key, ErrNotFound)
	}
	return fmt.Errorf("%s Box %s: %w", act, b.Key, ErrNotBoxOwner)
}

// Claimable says whether by may start a task in the Box now, and when not, why in words a person reads. An asleep Box
// is claimable: the task wakes it. With wait, a Box still being made or with a task working in it is claimable too: the
// task queues.
func (b Box) Claimable(by Person, wait bool) error {
	if err := b.Allows(by, ActClaim); err != nil {
		return err
	}
	switch b.State {
	case HeldBoxCreating:
		if !wait {
			return BoxRefusal(fmt.Sprintf("Box %s is still being made. Start this task with wait and it starts when the Box is ready.", b.Name))
		}
	case HeldBoxFailed:
		return BoxRefusal(fmt.Sprintf("Box %s failed, so a task cannot start in it: %s", b.Name, b.Reason))
	case HeldBoxStopped:
		return BoxRefusal(fmt.Sprintf("Box %s is stopped, so a task cannot start in it.", b.Name))
	case HeldBoxDeleted:
		return fmt.Errorf("Box %s: %w", b.Key, ErrNotFound)
	case HeldBoxRunning, HeldBoxAsleep:
	}
	if b.Task != "" && !wait {
		return BoxRefusal(fmt.Sprintf("Box %s has task %s working in it. Start this task with wait and it starts when that one ends, or start it in another Box.", b.Name, b.Task))
	}
	return nil
}

// Takes is why the Box does not take task, queued in it, now, empty when it does, and whether that lasts: a Box that
// failed or was deleted takes no task again.
func (b Box) Takes(task TaskID) (why string, never bool) {
	switch {
	case b.State == HeldBoxDeleted:
		return fmt.Sprintf("Box %s was deleted, so a task cannot start in it.", b.Name), true
	case b.State == HeldBoxFailed:
		return b.Claimable(b.Owner, true).Error(), true
	case b.State == HeldBoxCreating:
		return fmt.Sprintf("Box %s is still being made. This task starts once it is ready.", b.Name), false
	case b.Task == task:
		return "", false
	case b.Task != "":
		return fmt.Sprintf("Box %s has task %s working in it. This task starts once that one ends.", b.Name, b.Task), false
	}
	if err := b.Claimable(b.Owner, true); err != nil {
		return err.Error(), false
	}
	return "", false
}

// BoxHolder is a held Box that takes a slot of its host with no task working in it, as a room names it.
type BoxHolder struct {
	Key   TaskID
	Name  BoxName
	Owner Person
}

// Said is the Box as a sentence names it, with its owner as the reader knows them.
func (h BoxHolder) Said(owner string) string { return fmt.Sprintf("Box %s of %s", h.Name, owner) }
