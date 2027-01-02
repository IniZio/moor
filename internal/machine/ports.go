package machine

import (
	"context"
	"io"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// Store keeps machines and finds the tasks placement needs.
type Store interface {
	AddMachine(ctx context.Context, a domain.MachineAdd) error
	JoinMachine(ctx context.Context, j domain.MachineJoin) error
	Machines(ctx context.Context) ([]domain.Machine, error)
	Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error)
	Heard(ctx context.Context, id domain.RunnerID, gen int64, at time.Time) (bool, error)
	NoteUpdate(ctx context.Context, id domain.RunnerID, u domain.MachineUpdate) error
	NoteBox(ctx context.Context, id domain.RunnerID, image, content string) (bool, error)
	NoteLayout(ctx context.Context, id domain.RunnerID, layout domain.MachineLayout) (bool, error)
	// NoteSlots records how many slots the machine's runner has.
	NoteSlots(ctx context.Context, id domain.RunnerID, slots int) error
	// SetMachineSlots records the number of slots a person set for the machine, or clears it for nil.
	SetMachineSlots(ctx context.Context, id domain.RunnerID, slots *int) error
	// SetDefaultHost makes a joined host the one work that names no host goes to, or clears it for an empty id.
	SetDefaultHost(ctx context.Context, id domain.RunnerID) error
	// NoteShort records what the machine's host is short of while it holds tasks back, the zero value for nothing.
	NoteShort(ctx context.Context, id domain.RunnerID, short domain.HostShort) error
	NoteRoom(ctx context.Context, id domain.RunnerID, gen int64, room *domain.Room) (bool, error)
	DrainMachine(ctx context.Context, id domain.RunnerID, at time.Time) error
	DisconnectMachine(ctx context.Context, id domain.RunnerID) error
	ResumeMachine(ctx context.Context, id domain.RunnerID) error
	RevokeMachine(ctx context.Context, id domain.RunnerID, at time.Time) error
	RemoveMachine(ctx context.Context, id domain.RunnerID) error
	// WaitingTasks lists up to limit queued tasks in queue order: those a person waits on first, then the rest, each group
	// first in the queue first, each at the time it joined the queue, or at the age of the oldest task that waits for the
	// tasks it started and waits for it, when that is older.
	WaitingTasks(ctx context.Context, limit int) ([]domain.TaskID, error)
	// WaitingQueue lists every queued task with the slots it holds, in the order of WaitingTasks.
	WaitingQueue(ctx context.Context) ([]domain.QueuedTask, error)
	TasksOn(ctx context.Context, id domain.RunnerID) ([]domain.Task, error)
	// TasksToType is TasksOn and, in the same read, the machine's done tasks that keep their session at now and were told
	// a held line since they ended, among their newest tail rows.
	TasksToType(ctx context.Context, id domain.RunnerID, now time.Time, tail int) ([]domain.Task, error)
	// QueuedPrepares lists the queued Prepare tasks that wait for the machine.
	QueuedPrepares(ctx context.Context, id domain.RunnerID) ([]domain.TaskID, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	HasNewer(ctx context.Context, t domain.Task) (bool, error)
	RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error)
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
	// NewestNote is the task's newest note of the phase, and false when it has none.
	NewestNote(ctx context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error)
}

// HeldBoxes keeps the Boxes people hold, as the store keeps them.
type HeldBoxes interface {
	BoxByKey(ctx context.Context, key domain.TaskID) (domain.Box, error)
	BoxNamed(ctx context.Context, owner domain.Person, name domain.BoxName) (domain.Box, error)
	BoxesOn(ctx context.Context, host domain.RunnerID) ([]domain.Box, error)
	Boxes(ctx context.Context, owner domain.Person) ([]domain.Box, error)
	AllBoxes(ctx context.Context) ([]domain.Box, error)
	MakeBox(ctx context.Context, b domain.Box) (domain.Box, error)
	SetBoxState(ctx context.Context, key domain.TaskID, host domain.RunnerID, state domain.HeldBoxState, at time.Time) error
	MoveBox(ctx context.Context, key domain.TaskID, from, to domain.HeldBoxState, reason string, at time.Time) error
	ClaimBox(ctx context.Context, key, task domain.TaskID, at time.Time) error
	FreeBox(ctx context.Context, key, task domain.TaskID, at time.Time) error
	DeleteBox(ctx context.Context, key domain.TaskID) error
	// DeleteBoxSpec deletes the own lines of the Box of key, none being no error.
	DeleteBoxSpec(ctx context.Context, key domain.TaskID) error
	NoteBoxUse(ctx context.Context, key domain.TaskID, at time.Time) error
	// NoteHeldBox keeps n as the phase's note of the Box on host, unless it has one as new.
	NoteHeldBox(ctx context.Context, key domain.TaskID, host domain.RunnerID, phase string, n domain.BoxNote) error
	// EndBoxCommand records how exec e of a held Box ended, unless it has an end already or is not kept.
	EndBoxCommand(ctx context.Context, e domain.BoxExec, phase domain.CommandPhase, code int, at time.Time) error
	// UnendedBoxCommands lists the commands that started before before and read as running in the running Boxes on host.
	UnendedBoxCommands(ctx context.Context, host domain.RunnerID, before time.Time) ([]domain.BoxExec, error)
	// QueuedIn lists the queued tasks started in a Box on host, oldest first.
	QueuedIn(ctx context.Context, host domain.RunnerID) ([]domain.Task, error)
}

// Warm picks the warm state a task starts from and gives a machine its warm builds, as package warm does.
type Warm interface {
	Pick(ctx context.Context, repo domain.Repo, layout domain.Layout, machine domain.RunnerID, warmOK bool) domain.WarmPick
	Next(ctx context.Context, machine domain.RunnerID) (domain.WarmBuild, bool, error)
	Done(ctx context.Context, b domain.WarmBuild, got domain.WarmState, failure string) error
	// Tidy drops the machine's warm states that should go. It asks the machine through remove, which names the keys a
	// Box still runs from. sweep is true when the machine should clear what a build that died left, even with nothing to remove.
	Tidy(ctx context.Context, machine domain.RunnerID, sweep bool, remove func(ctx context.Context, keys []string) (busy []string, err error)) error
	Soon()
	// Known names the key of each of the machine's warm rows, whatever its phase.
	Known(ctx context.Context, machine domain.RunnerID) ([]string, error)
	// Forget drops the machine's row of the warm state key, as its removal does, for a state the machine no longer has.
	Forget(ctx context.Context, machine domain.RunnerID, key string) error
	// Preparation is the row of the state the Prepare task t makes, or domain.ErrNotFound when it is gone.
	Preparation(ctx context.Context, t domain.Task) (domain.WarmRow, error)
	// Advance records step s of that state and gives the row as it then is. A step the row is past changes nothing.
	Advance(ctx context.Context, t domain.Task, s domain.PrepareStep) (domain.WarmRow, error)
	// Saves lists the tasks on the machine whose state is being saved or checked, and fails the states of ended ones.
	Saves(ctx context.Context, machine domain.RunnerID) ([]domain.TaskID, error)
}

// Tasks is the task service calls a runner's reports become.
type Tasks interface {
	Report(ctx context.Context, id domain.TaskID, r task.Report) (task.Outcome, error)
	MachineRevoked(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// TimeLimit fails a running task whose deadline has passed. Before the deadline it changes nothing.
	TimeLimit(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// WantSlot has a task that gave up its slot wait to get it back. It changes nothing on any other task.
	WantSlot(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// Released records that the keep window of a done or failed task ended. It is refused while the window runs.
	Released(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// ReleasedOverCap records that a machine holding more than keep ended tasks releases this one.
	ReleasedOverCap(ctx context.Context, id domain.TaskID, keep int) (task.Outcome, error)
	// SessionNotSaved notes once on the task that its agent's session was not saved, and why.
	SessionNotSaved(ctx context.Context, id domain.TaskID, reason string) (task.Outcome, error)
	ReviewTurn(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	ReviewAgain(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	ReviewFailed(ctx context.Context, id domain.TaskID, reason string) (task.Outcome, error)
}

// Peer is a runner as its link's handshake showed it. OS and Arch are empty for a build that cannot update itself.
type Peer struct {
	ID              domain.RunnerID
	Gen             int64
	Build, OS, Arch string
	// Content is the checksum of the runner without its version, empty from a runner that does not tell it.
	Content string
	// Provider is domain.ProviderKube for a runner its deployment updates; it is never offered an update.
	Provider string
	// RoomByBox is domain.HostFacts.RoomByBox, as the runner said it at this link.
	RoomByBox bool
}

// Releases names the build a linked runner should run. ok is false when no update is to be sent, and note then
// says why a runner of another build is not offered one, or is empty when nothing is due.
type Releases interface {
	Update(ctx context.Context, p Peer) (u wire.Update, note string, ok bool)
}

type Clock interface {
	Now() time.Time
}

// Link is the portal's end of one runner link, already through its handshake.
type Link interface {
	Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error)
	Done() <-chan struct{}
	Close() error
}

// Stream is one op the portal opened on a link. Read and Write carry the raw bytes after the reply,
// such as term.attach frames.
type Stream interface {
	Recv(v any) error
	io.ReadWriter
	Close() error
}
