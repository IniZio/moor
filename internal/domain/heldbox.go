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
	Task  TaskID // the task working in it now, empty for none
	// SleepAfter is how long it runs with nothing working in it before it sleeps, zero for never.
	SleepAfter time.Duration
	CreatedAt  time.Time
	ChangedAt  time.Time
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
