package inbound

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Tx is the store inside one transaction: the task store the task service reads and writes through, the rows of a
// delivery, and the threads, which hold the one task of each conversation on every surface.
type Tx interface {
	task.Store
	NextTaskID(ctx context.Context) (domain.TaskID, error)
	// RecordInbound stores a delivery and says whether it was the first of its id.
	RecordInbound(ctx context.Context, ev domain.InboundEvent) (bool, error)
	LinkInbound(ctx context.Context, source domain.EventSource, delivery string, id domain.TaskID) error
	FinishInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) error
	// Inbound reads a stored delivery and the tasks it started.
	Inbound(ctx context.Context, source domain.EventSource, delivery string) (domain.InboundEvent, []domain.TaskID, error)
	// ReclaimInbound takes a stored delivery whose outcome is still outcome as received again; of two at once, one does.
	ReclaimInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) (bool, error)
	// PullOpener is the newest task that opened the pull request numbered pull on repo, and false when none did.
	PullOpener(ctx context.Context, repo domain.Repo, pull int) (domain.TaskID, bool, error)
	// PersonOf is the person the account is linked to, false when nobody linked it.
	PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error)
	// WaitingDelivery is the stored delivery whose outcome ends in mark, with that outcome; false when none does.
	WaitingDelivery(ctx context.Context, source domain.EventSource, mark string) (string, string, bool, error)
	Thread(ctx context.Context, k domain.ThreadKey) (domain.Thread, bool, error)
	// OpenThread stores a new waiting thread and says whether it was the first of its key; a second waits for the first.
	OpenThread(ctx context.Context, k domain.ThreadKey, th domain.Thread, at time.Time) (bool, error)
	// StartThread gives a waiting thread its task and says whether it was still waiting; of two at once, one does.
	StartThread(ctx context.Context, k domain.ThreadKey, id domain.TaskID) (bool, error)
	ClearThreadText(ctx context.Context, k domain.ThreadKey) error
	// Asks lists the task's asks, answered or not, in the order they were asked.
	Asks(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
}

// People reads the person an account is linked to, with no transaction open.
type People interface {
	// PersonOf is the person the account is linked to, false when nobody linked it.
	PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error)
}

// Threads reads a thread's row, and the task that opened a pull request, with no transaction open.
type Threads interface {
	Thread(ctx context.Context, k domain.ThreadKey) (domain.Thread, bool, error)
	// PullOpener is the newest task that opened the pull request numbered pull on repo, and false when none did.
	PullOpener(ctx context.Context, repo domain.Repo, pull int) (domain.TaskID, bool, error)
}

// Comments reads a comment as its source gives it now.
type Comments interface {
	// Comment reads comment id on repo, with its writer's permission when it names the App, and false when it is gone.
	Comment(ctx context.Context, repo domain.Repo, id int64) (domain.Comment, bool, error)
}

// PullHeads reads the pull request a mention starts a task on.
type PullHeads interface {
	PullHead(ctx context.Context, repo domain.Repo, number int) (domain.PullHead, error)
}

// SaidStore keeps the deliveries of a chat surface, stored as they came before anything reads them, and runs the
// transaction that routes one.
type SaidStore interface {
	RecordInbound(ctx context.Context, ev domain.InboundEvent) (bool, error)
	// UnreadInbound lists at most limit deliveries of source stored and not read yet, oldest first.
	UnreadInbound(ctx context.Context, source domain.EventSource, limit int) ([]domain.InboundEvent, error)
	// TriedInbound counts a failed pass of a delivery not read yet and gives the count, 0 once it was read.
	TriedInbound(ctx context.Context, source domain.EventSource, delivery string) (int, error)
	FinishInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) error
	InSaidTx(ctx context.Context, fn func(tx Tx) error) error
}

// SaidReader reads a delivery stored as it came into what the route needs, asking the surface who wrote it and where.
type SaidReader interface {
	Read(ctx context.Context, ev domain.InboundEvent) (domain.Inbound, error)
}

// Hands types a stored held line into its task's session when this replica holds the task's link.
type Hands interface {
	HandHeld(ctx context.Context, id domain.TaskID, d domain.MessageData)
}

// Seen acknowledges, on the surface it was written on, a line a person wrote outside moor that started a task.
type Seen interface {
	Saw(ctx context.Context, id domain.TaskID, d domain.MessageData)
}

// Store runs fn in one transaction, which commits when fn returns nil.
type Store interface {
	InTx(ctx context.Context, fn func(tx Tx) error) error
}

// Specs lists the task specs of the team's home.
type Specs interface {
	TaskSpecs(ctx context.Context) ([]domain.SpecFile, error)
}

// SettledRepos lists the repositories that have settings in moor, the ones its people work with.
type SettledRepos interface {
	RepoSpecRepos(ctx context.Context) ([]domain.Repo, error)
}

// Allowed lists the repositories the newest settings allow.
type Allowed interface {
	Allowed(ctx context.Context) ([]domain.Repo, error)
}

// Linker reads a link a person pasted into the event it stands for. It returns domain.ErrBadLink, wrapped, for text
// that is not such a link.
type Linker interface {
	Occurrence(ctx context.Context, link string) (domain.Occurrence, error)
}

// Crons reads a spec's schedule entries: whether one fires in the minute that starts at minute, and that minute
// in the entry's time zone.
type Crons interface {
	Fires(s domain.ScheduleOn, minute time.Time) (time.Time, bool)
}

// Branches reads a repository's default branch, and the commit at its head, empty for a repository with none.
type Branches interface {
	DefaultBranch(ctx context.Context, repo domain.Repo) (string, error)
	DefaultCommit(ctx context.Context, repo domain.Repo) (domain.Commit, error)
}

// Starter is the task service a Run starts its one task through, and the numbers it takes.
type Starter interface {
	StartByEvent(ctx context.Context, in task.EventInput) (task.Outcome, error)
}

// Callers reads and notes the tasks that start tasks, and the tasks they started.
type Callers interface {
	// StartedBy lists the tasks task_start handed the task parent, whatever their state: those it started, and those
	// running already that a start answered with.
	StartedBy(ctx context.Context, parent domain.TaskID) ([]domain.Task, error)
	LiveInGroup(ctx context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error)
	// Note adds a note to the task's rows.
	Note(ctx context.Context, id domain.TaskID, text string) error
	// Versions lists a task's result versions in order.
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
}

// Waits moves a task to wait for the tasks it started, as task.Service.WaitForStarted does.
type Waits interface {
	WaitForStarted(ctx context.Context, id domain.TaskID) (task.Outcome, error)
}

// Ahead finds the run that holds a queued task back.
type Ahead interface {
	RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error)
}

// Numbers hands out task ids.
type Numbers interface {
	NextTaskID(ctx context.Context) (domain.TaskID, error)
}
