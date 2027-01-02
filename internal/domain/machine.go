package domain

import (
	"errors"
	"fmt"
	"time"
)

// A machine is a Docker host that runs tasks. Its RunnerID is the machine's id.

var (
	// ErrNotEnroller is a row action by a member other than the one who enrolled the machine.
	ErrNotEnroller = errors.New("only the member who enrolled the host controls it")
	// ErrJoinRefused is a join whose token is unknown, used, expired or for another machine.
	ErrJoinRefused = errors.New("the join token is not valid")
	// ErrNotDraining is a resume of a machine that is not draining.
	ErrNotDraining = errors.New("only a draining host can be resumed")
	// ErrNotRevoked is a remove of a machine that has joined and is not revoked.
	ErrNotRevoked = errors.New("only a revoked host can be removed")
	// ErrBadSlots is a number of slots a person set that is not a whole number from 1 to MaxSlots.
	ErrBadSlots = errors.New("slots are a whole number from 1 to 99")
	// ErrNoSession is a terminal, screen or input for a task with no live session to reach.
	ErrNoSession = errors.New("the task has no live session")
	// ErrLinkMoving is a kept session whose machine's link no replica holds fresh right now, as while the portal
	// rolls out or the runner restarts. There is no live session to reach until the runner links again.
	ErrLinkMoving = fmt.Errorf("the task's host is linking again: %w", ErrNoSession)
	// ErrOldRunner is an ask the task's runner speaks too old a protocol for.
	ErrOldRunner = errors.New("the task's runner is too old")
	// ErrNoScreen is a Box whose display no viewer could open. The runner's words for it end with the viewer's reason.
	ErrNoScreen = errors.New("the Box has no screen")
)

// MachineState is what a machine row shows. It is derived from the row and the clock, never stored.
type MachineState string

const (
	// MachineJoining is a machine whose join command has not been run yet.
	MachineJoining  MachineState = "joining"
	MachineLinked   MachineState = "linked"
	MachineDraining MachineState = "draining"
	MachineOffline  MachineState = "offline"
	MachineRevoked  MachineState = "revoked"
)

// LinkFresh is how long after the holder last heard the runner the machine still counts as linked.
const LinkFresh = 15 * time.Second

// ReconnectWindow is how long after the portal last heard a machine that holds no link it still counts as about to
// link again, as while the portal rolls out and every link is dropped for a short while.
const ReconnectWindow = time.Minute

// RelinkWindow is how long after the portal last heard a host it still counts as restarting. A runner's restart takes up
// to 90 seconds, and a call made near its end is worth holding too.
const RelinkWindow = 2 * time.Minute

// Machine is one row of the machines table, plus the count of tasks it runs.
type Machine struct {
	ID         RunnerID
	Name       string
	EnrolledBy Person
	PubKey     []byte
	Build      string
	// LinkGen orders links: each new link bumps it, and so do disconnect and revoke, which ends
	// the link of any older generation. Holder names the portal replica holding the newest link,
	// empty when no replica holds one.
	LinkGen       int64
	Holder        string
	HeardAt       time.Time
	DrainingSince time.Time
	RevokedAt     time.Time
	CreatedAt     time.Time
	// JoinExpiresAt is when the command that joins a machine stops working, zero once it joined.
	JoinExpiresAt time.Time
	// Update is where the last update the portal offered stands.
	Update MachineUpdate
	// BoxContent is the content id the runner gave for the Box image named BoxImage, empty before it gave one.
	BoxImage, BoxContent string
	// Layout is where the machine's runner lays a task's work trees out, and so where its warm builds set up.
	Layout MachineLayout
	// Running counts the tasks on this machine that hold a slot: those starting, running, delivering or waiting for a
	// person.
	Running int
	// Slots is how many slots the machine's runner said it has when its link last came up, 0 when no link has said yet.
	// Read SlotCount for the number the host runs, which a person may have set otherwise.
	Slots int
	// SlotsSet is the number of slots a person set for the machine, nil when none did.
	SlotsSet *int
	// Waiting counts the tasks on this machine that wait and hold no slot, but the machine must
	// still finish them.
	Waiting int
	// Short is what the machine's host is short of while it holds back the tasks it would take, empty otherwise.
	Short HostShort
	// Room is what the machine's link last stored of what it can take, nil while the row has none: before its first
	// pass, after a pass that failed, and on a row an older build wrote.
	Room *Room
	// Can is what the runner read of the host at its last link, nil for a runner that reports none.
	Can *HostFacts
	// Default says work that names no host goes to this one alone.
	Default bool
}

// MaxSlots is the most slots a person may set for a host.
const MaxSlots = 99

// ValidSlots tells whether n is a number of slots a person may set.
func ValidSlots(n int) bool { return n >= 1 && n <= MaxSlots }

// EffectiveSlots is how many Boxes a host runs at once, or tasks where each takes its room from its start: the number a person set when there is one, and else what its
// runner reports. Every reader of a host's slots decides it here.
func EffectiveSlots(set *int, reported int) int {
	if set != nil {
		return *set
	}
	return reported
}

// SlotCount is the slots the machine runs tasks in, as the row has them.
func (m Machine) SlotCount() int { return EffectiveSlots(m.SlotsSet, m.Slots) }

// SlotsInUse is the slots taken on the machine as its link's last placement counted them, and 0 while no link holds it.
func (m Machine) SlotsInUse(now time.Time) int {
	if s := m.State(now); m.Room == nil || s != MachineLinked && s != MachineDraining {
		return 0
	}
	return m.Room.Taken
}

// HostShort is what a host is short of, as the phase of a note and its detail, such as "queued for processors" and
// "engine-03 has under 2 processors free". The zero value is short of nothing.
type HostShort struct {
	Phase, Detail string
}

// Unfinished is how many tasks the machine must still finish: those that hold a slot and those that wait for the tasks
// they started.
func (m Machine) Unfinished() int { return m.Running + m.Waiting }

// UpdateState is where the last update the portal offered a machine stands. The empty state is no update due.
type UpdateState string

const (
	// UpdateUpdating is an offer the runner has not answered: it stages the build, waits up to its boot wait for the
	// starts and warm builds in flight, then swaps and restarts. Its tasks keep running; it refuses new starts while it
	// waits and restarts.
	UpdateUpdating UpdateState = "updating"
	// UpdateRefused is an update the runner refused or could not be offered; the machine keeps its build.
	UpdateRefused UpdateState = "refused"
)

// MachineUpdate is the last update the portal offered a machine: the build, why it was refused, and when it was offered.
type MachineUpdate struct {
	State  UpdateState
	Build  string
	Reason string
	Since  time.Time
}

// State reads the row at now. A revoke outranks a drain, and a drain outranks the link.
func (m Machine) State(now time.Time) MachineState {
	switch {
	case !m.RevokedAt.IsZero():
		return MachineRevoked
	case len(m.PubKey) == 0:
		return MachineJoining
	case !m.DrainingSince.IsZero():
		return MachineDraining
	case m.Holder != "" && now.Sub(m.HeardAt) <= LinkFresh:
		return MachineLinked
	}
	return MachineOffline
}

// Relinks tells whether the host was heard so lately that a link missing now is a restart, which ends by itself.
func (m Machine) Relinks(now time.Time) bool {
	return m.RevokedAt.IsZero() && len(m.PubKey) > 0 && now.Sub(m.HeardAt) <= RelinkWindow
}

// MachineAdd is a new machine row with its one-time join token, stored hashed.
type MachineAdd struct {
	ID            RunnerID
	EnrolledBy    Person
	JoinHash      []byte
	JoinExpiresAt time.Time
	CreatedAt     time.Time
}

// MachineJoin burns the join token whose hash is JoinHash and stores the runner's key and name.
type MachineJoin struct {
	ID       RunnerID
	JoinHash []byte
	Name     string
	PubKey   []byte
	At       time.Time
}

// MachineAction is a row action, allowed only to the member who enrolled the machine.
type MachineAction string

const (
	Drain      MachineAction = "drain"
	Resume     MachineAction = "resume"
	Disconnect MachineAction = "disconnect"
	Revoke     MachineAction = "revoke"
	Remove     MachineAction = "remove"
)

// Enrolled is a new machine and the command that joins it, which is shown once, until ExpiresAt.
type Enrolled struct {
	Machine     Machine
	JoinCommand string
	ExpiresAt   time.Time
	// Token, Key and Args are the join command's one-time token, key file and the operator's runner flags.
	Token, Key string
	Args       []string
}

// MachineActed is what a row action did: the machine as it was before, and how many tasks a revoke failed.
type MachineActed struct {
	Machine Machine
	Failed  int
}
