// Package conversation puts what people say to a task's agent into its session: a line at once, one held until the agent
// starts, and the answers to its asks, each in turn and never into the middle of a person's own line.
package conversation

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Tasks reads a task.
type Tasks interface {
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
}

// Newer tells whether a task of the same work as t started after it, which shortens t's keep window.
type Newer interface {
	HasNewer(ctx context.Context, t domain.Task) (bool, error)
}

// Steerer tells the task of what is typed to it.
type Steerer interface {
	// Steer is typing to the task. It is refused on one that cannot take it.
	Steer(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// PersonWantsSlot has a task that gave up its machine slot wait to get it back, as a person sent an answer again. It
	// is never refused by the limit on the agent's own asks.
	PersonWantsSlot(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// Reopen puts an ended task whose containers are gone back in the queue with d held for its start. It is refused on
	// any other task, and with a *domain.KeyGoneError when the task's starter has no agent key now.
	Reopen(ctx context.Context, id domain.TaskID, d domain.MessageData) (task.Outcome, error)
}

// Typist types a line into a task's session over its machine's link. TermHolder says whether this replica holds that
// link, and if not, the holder another replica named for itself.
type Typist interface {
	TermHolder(ctx context.Context, id domain.TaskID) (holder string, here bool, err error)
	// Type says what the line waits for when the runner held it, domain.HeldStart or domain.HeldScreen, empty when it
	// went in. line names a person's line, which the runner notes by it once it went in.
	Type(ctx context.Context, id domain.TaskID, text, line string) (string, error)
	// TypeHeld types a person's held line as Type does, and notes it out when it went in at once, which the runner
	// does not.
	TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error)
}

// Peers says a line as by on the replica holder, which holds the task's link, and tells whether the runner held it.
// SayAt keeps it there as by's message; TypeAt keeps none, for a line moor wrote, such as an ask's answer.
type Peers interface {
	SayAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error)
	TypeAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error)
}

// sayAt is how a line reaches the replica that holds its task's link: one of the Peers methods, taken only when it does.
type sayAt func(p Peers, ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error)

// Asks is the asks of a task whose answers are typed.
type Asks interface {
	List(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
	// Claim takes an answer due or failed for typing, so one caller types it, and refuses one taken already.
	Claim(ctx context.Context, id domain.TaskID, ask int64) (domain.Ask, error)
	// Deliver keeps how typing an answer went.
	Deliver(ctx context.Context, id domain.TaskID, ask int64, d domain.AnswerDelivery, why string) (domain.Ask, error)
}

// Recorder adds a line of a task's conversation to its stream.
type Recorder interface {
	RecordMessage(ctx context.Context, id domain.TaskID, d domain.MessageData) (task.Outcome, error)
}

// Noter puts a note row on a task, which its page shows.
type Noter interface {
	RecordNote(ctx context.Context, id domain.TaskID, text string) (task.Outcome, error)
}

// Echo posts a line a person typed in moor to the chat thread its task was started on, under the line's id.
type Echo interface {
	Typed(ctx context.Context, id domain.TaskID, by domain.Person, text, line string)
}

// Deps are the parts the service calls. Left nil, Messages keeps no line, Notes keeps no note, Echo posts no typed line, Asks has no answer to
// type, Newer finds no newer run, and Now is the time of day.
type Deps struct {
	Tasks    Tasks
	Newer    Newer
	Now      func() time.Time
	Act      Steerer
	Lines    Typist
	Peers    Peers
	Asks     Asks
	Messages Recorder
	Notes    Noter
	Echo     Echo
	Keyboard *Keyboard
}

// Service is the one way a line reaches a task's agent.
type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d: d} }
