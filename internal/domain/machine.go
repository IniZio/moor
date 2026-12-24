package domain

import (
	"errors"
	"fmt"
	"time"
)

// A machine is a Docker host that runs tasks. Its RunnerID is the machine's id.

var (
	// ErrNotEnroller is a row action by a member other than the one who enrolled the machine.
	ErrNotEnroller = errors.New("only the member who enrolled the machine controls it")
	// ErrJoinRefused is a join whose token is unknown, used, expired or for another machine.
	ErrJoinRefused = errors.New("the join token is not valid")
	// ErrNotDraining is a resume of a machine that is not draining.
	ErrNotDraining = errors.New("only a draining machine can be resumed")
	// ErrNotRevoked is a remove of a machine that has joined and is not revoked.
	ErrNotRevoked = errors.New("only a revoked machine can be removed")
	// ErrNoSession is a terminal, screen or input for a task with no live session to reach.
	ErrNoSession = errors.New("the task has no live session")
	// ErrLinkMoving is a kept session whose machine's link no replica holds fresh right now, as while the portal
	// rolls out or the runner restarts. There is no live session to reach until the runner links again.
	ErrLinkMoving = fmt.Errorf("the task's machine is linking again: %w", ErrNoSession)
	// ErrOldRunner is an ask the task's runner speaks too old a protocol for.
	ErrOldRunner = errors.New("the task's runner is too old")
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
	Slots int
	// Held is the slots the tasks that Running counts hold: each holds its Boxes, and one when its Boxes is 0.
	Held int
	// Waiting counts the tasks on this machine that wait for the tasks they started. They hold no slot, but the machine
	// must still finish them.
	Waiting int
	// Short is what the machine's host is short of while it holds back the tasks it would take, empty otherwise.
	Short HostShort
	// Room is what the machine's link last stored of what it can take, nil while the row has none: before its first
	// pass, after a pass that failed, and on a row an older build wrote.
	Room *Room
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

// UpdateWait is the wait of a waiting task that machine updates hold back: every linked machine is updating or busy and
// one is updating. Placement skips a machine whose update is out, so no task starts on one. Kind is empty otherwise.
func UpdateWait(ms []Machine, now time.Time) Wait {
	var updating, busy []RunnerID
	for _, m := range ms {
		if m.State(now) != MachineLinked {
			continue
		}
		switch {
		case m.Update.State == UpdateUpdating:
			updating = append(updating, m.ID)
		case m.Running == 0:
			return Wait{}
		default:
			busy = append(busy, m.ID)
		}
	}
	if len(updating) == 0 {
		return Wait{}
	}
	return Wait{Kind: WaitUpdating, Machines: updating, Busy: busy}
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
}

// MachineActed is what a row action did: the machine as it was before, and how many tasks a revoke failed.
type MachineActed struct {
	Machine Machine
	Failed  int
}
