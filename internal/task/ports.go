package task

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Store keeps tasks, their events and their result versions. It speaks only domain types, so an
// adapter can implement it without importing this package.
type Store interface {
	NamedTaskStore
	// Load and ByKey return domain.ErrNotFound for no row.
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	ByKey(ctx context.Context, key domain.TaskKey) (domain.Task, error)
	// LiveInGroup lists the live tasks of one repository, spec, event source and event group, oldest first.
	LiveInGroup(ctx context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error)
	// HasNewer tells whether a task of the same work (domain.Task.Work) was created after t and is past waiting.
	HasNewer(ctx context.Context, t domain.Task) (bool, error)
	// Versions lists a task's result versions in order.
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
	// HasNote tells whether the task has a note row with exactly this text.
	HasNote(ctx context.Context, id domain.TaskID, text string) (bool, error)
	// HasRunNote is HasNote over the rows of the task's newest run: those after its newest PhaseReopened note.
	HasRunNote(ctx context.Context, id domain.TaskID, text string) (bool, error)
	// HasRow tells whether the task has a row of the kind whose data holds every field of match, a JSON object.
	HasRow(ctx context.Context, id domain.TaskID, kind domain.EventKind, match json.RawMessage) (bool, error)
	// NewestNote is the task's newest note of the phase, and false when it has none.
	NewestNote(ctx context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error)
	// EventsAfter lists up to limit event rows of the task whose seq is above after, in seq order.
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
	// NewestState is the task's newest state row, and false when it has none.
	NewestState(ctx context.Context, id domain.TaskID) (domain.EventRow, bool, error)
	// LatestTaskSpec is the newest version of the task spec in file, or domain.ErrNotFound when it has none.
	LatestTaskSpec(ctx context.Context, file string) (domain.SettingsVersion, error)
	// Save applies w in one transaction. It returns the task as stored, with its version bumped.
	Save(ctx context.Context, w domain.TaskWrite) (domain.Task, error)
}

// NamedTaskStore keeps the tasks a thread's agent names under its session: domain.ErrNotFound for a number it has not named,
// and number 0 names a new one.
type NamedTaskStore interface {
	NameTask(ctx context.Context, session domain.TaskID, number int, title, ask string, at time.Time) (domain.NamedTask, error)
	FinishNamedTask(ctx context.Context, session domain.TaskID, number int, result, output string, at time.Time) (domain.NamedTask, error)
	NamedTasks(ctx context.Context, session domain.TaskID) ([]domain.NamedTask, error)
}

type Clock interface {
	Now() time.Time
}

// Config holds the fixed product limits. A zero duration means no limit.
type Config struct {
	TimeLimit  time.Duration
	KeepWindow time.Duration
	// AskExpiry is how long a task an event started waits on its agent's ask. One a person started waits for good.
	AskExpiry time.Duration
	// StuckLimit is how long a task an event started waits at a terminal prompt nobody can be told of before it fails.
	StuckLimit time.Duration
	// Watches reads who watches what, which tells whether anyone can be told of a terminal prompt. Nil means nobody.
	Watches func(context.Context) (map[domain.Person]domain.Watches, error) // Answerable lists the event sources whose tasks post their result back, so they go through
	// delivering. A task of any other source, and a plain-prompt task, is done on its accepted publish.
	Answerable map[domain.EventSource]bool
	// Attempts caps the reads and writes an operation repeats when it loses a race. Zero means 5.
	Attempts int
	// Harnesses reads the settings once and gives what picks the launcher a new task runs when it names none, and
	// the experiment arms that chose it. Nil means domain.DefaultHarness.
	Harnesses func(context.Context) (domain.Harnesses, error)
	// Blobs holds the files of results published as a manifest. Nil means domain.NoBlobs.
	Blobs domain.BlobStore
	// OwnKey refuses who a start by hand on the harness, with a *domain.MissingKeyError, when the harness needs an agent
	// key who stored no value of. Nil refuses none.
	OwnKey func(ctx context.Context, who domain.Person, harness string) error
	// PromptForge reads the GitHub access the settings of repo give the prompts started there, and the version of the
	// settings it read. No grants means the settings set none. Nil reads none.
	PromptForge func(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error)
	// Admit refuses a task on repo, before it is made, with a *domain.StartRefusedError when its start would fail for
	// a reason waiting does not mend. An error stops the task, so Admit answers nil for what it could not read: the task
	// is then made and its start checks again. Nil refuses none.
	Admit func(ctx context.Context, repo domain.Repo) error
}

// EffectKind is something the caller must do after the write, which this package cannot.
type EffectKind uint8

const (
	// StopJob asks the runner to remove the task's desk, Box and proxy.
	StopJob EffectKind = iota + 1
	// SendReviewTurn asks the session to send the task's review prompt.
	SendReviewTurn
	// Deliver asks the bridge to create or edit the task's delivery for Version.
	Deliver
	// Started asks the bridge to show a task its event just started, such as in the checks of a commit. The caller
	// that starts event tasks adds it, since only it knows the task is new.
	Started
	// Superseded names a task a newer event ended, since a supersede inside the event's transaction runs no hook.
	Superseded
)

// Effect is derived from the task's state, so a repeated call reports it again until the caller acts.
type Effect struct {
	Kind    EffectKind
	Task    domain.TaskID
	Runner  domain.RunnerID
	Run     int64
	Gen     int64
	Version int
}

// Outcome is what one operation did. No Events means the call changed nothing.
type Outcome struct {
	Task    domain.Task
	Events  []domain.EventRow
	Effects []Effect
}

// Woke tells whether o moved its task's state, as a steer does when it wakes an idle task and not when the task runs.
func Woke(o Outcome) bool {
	return slices.ContainsFunc(o.Events, func(r domain.EventRow) bool { return r.Kind == domain.KindState })
}

func (o *Outcome) merge(other Outcome) {
	o.Events = append(o.Events, other.Events...)
	o.Effects = append(o.Effects, other.Effects...)
}
