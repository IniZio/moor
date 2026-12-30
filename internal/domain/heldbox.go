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
	State HeldBoxState
	// Reason is why a failed Box failed, or why an asleep one could not wake, in words a person reads.
	Reason string
	Task   TaskID // the task working in it now, empty for none
	// SleepAfter is how long it runs with nothing working in it before it sleeps, zero for never.
	SleepAfter time.Duration
	// UsedAt is when a person's bytes last went into it, zero for never.
	UsedAt    time.Time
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

// BoxRefusal is why moor made no held Box, in words a person reads.
type BoxRefusal string

func (r BoxRefusal) Error() string { return string(r) }

// heldBoxPrefix starts the key of every held Box, which no task id or warm build has.
const heldBoxPrefix = "box-"

// HeldBoxKey is the Docker key of the held Box of id, which its containers' labels and names carry as a task's id.
func HeldBoxKey(id int64) TaskID { return TaskID(heldBoxPrefix + strconv.FormatInt(id, 10)) }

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
)

// Allows says whether by may do act to b. Only the owner changes it. Entering is the Box shell's rule as well:
// whoever may see the task working in it, which seesTask says. A person refused entry has no sight of the Box at all.
func (b Box) Allows(by Person, act BoxAct, seesTask bool) error {
	switch {
	case by == b.Owner:
		return nil
	case act == ActEnter && b.Task != "" && seesTask:
		return nil
	case act == ActEnter:
		return fmt.Errorf("Box %s: %w", b.Key, ErrNotFound)
	}
	return fmt.Errorf("%s Box %s: %w", act, b.Key, ErrNotBoxOwner)
}

// BoxHolder is a held Box that takes a slot of its host with no task working in it, as a room names it.
type BoxHolder struct {
	Key   TaskID
	Name  BoxName
	Owner Person
}

// Said is the Box as a sentence names it, with its owner as the reader knows them.
func (h BoxHolder) Said(owner string) string { return fmt.Sprintf("Box %s of %s", h.Name, owner) }
