package domain

import (
	"encoding/json"
	"path"
	"strings"
	"time"
)

type (
	TaskID      string
	SkillName   string
	Commit      string
	RunnerID    string
	RepoHost    string
	RepoPath    string
	EventSource string
	EventGroup  string
	Revision    string
)

// Repo names a repository by its host and its path there, never by a bare path.
type Repo struct {
	Host RepoHost
	Path RepoPath
}

// Complete is true when both the host and the path are set.
func (r Repo) Complete() bool { return r.Host != "" && r.Path != "" }

func (r Repo) String() string { return string(r.Host) + "/" + string(r.Path) }

// Name is the last segment of the repository's path.
func (r Repo) Name() string { return path.Base(string(r.Path)) }

const tryMark = "+try-"

// ForTry is the group of a task of the arm run id: a group of its own, so the task supersedes nothing.
func (g EventGroup) ForTry(id TaskID) EventGroup { return g + EventGroup(tryMark+string(id)) }

// LacksArmRun tells whether the task's group has a Try's ending while the task holds no arm run. No store keeps such a
// task, since nothing would then tell that a Try measures it.
func (t Task) LacksArmRun() bool {
	return t.ArmRun == "" && t.Event != nil && strings.Contains(string(t.Event.Group), tryMark)
}

// Measured tells whether a Try measures the task, which its arm run alone decides. Such a task reads the forge and never
// writes to it, and posts nothing back to its event.
func (t Task) Measured() bool { return t.ArmRun != "" }

// Reopened tells whether the task starts again after it ran: a run's number counts the starts, so a task queued with a
// run behind it, or starting on its second, was queued again once it ended.
func (t Task) Reopened() bool { return t.Run > 1 || t.Run == 1 && t.State == Queued }

// Pins are the commits the task reads at, by repository: the pin of each other repository it names, and the commit of
// its own repository's default branch when it checks that out, which a pull request's ref is not.
func (t Task) Pins() map[Repo]Commit {
	pins := map[Repo]Commit{}
	for _, r := range t.Repos {
		if r.Repo != t.Repo && r.Commit != "" {
			pins[r.Repo] = r.Commit
		}
	}
	if t.Ref == "" && t.Commit != "" {
		pins[t.Repo] = t.Commit
	}
	return pins
}

// Slots is how many slots the task holds on its machine: its Boxes, and one for a task whose Boxes is 0.
func (t Task) Slots() int { return max(t.Boxes, 1) }

// Event is the integration event that started a task. Group and Context are opaque to the core.
type Event struct {
	Source  EventSource
	Group   EventGroup
	Rev     Revision
	Context json.RawMessage
}

// Spec names the task spec that started a task and its file in the team's home, both required.
type Spec struct {
	Name SpecName
	File string
}

type Task struct {
	ID     TaskID
	Repo   Repo
	Prompt string
	// ReviewPrompt is sent after the first publish. Empty means the task has no review step.
	ReviewPrompt string
	StartedBy    Person
	// Spec and Event are nil on a plain-prompt task. A person who runs a spec by hand starts a task with both.
	Spec  *Spec
	Event *Event
	// HomeCommit is the team's home commit the task's spec was read at, empty when the home has none.
	HomeCommit Commit
	// Prepare is set on a task that prepares its repository on one machine, and nil on any other.
	Prepare *Prepare
	// Lock is what the task started from, nil before its first start.
	Lock *Lock
	// DraftOf names the saved spec whose unsaved text a person tried, empty on any other task. A draft answers no event.
	DraftOf SpecName
	// Harness is the launcher in the desk image that runs the task. Empty only on a task from before it was stored.
	Harness string
	// Model is the model Harness runs on, as its saved task says. Empty leaves it to the launcher.
	Model string
	// Boxes is how many Boxes the task holds at once, as its saved task says. 0 when that does not say: Slots reads it as 1.
	Boxes int
	// SpecVersion is the version of SpecFileOf the task started under, 0 when it has none stored.
	SpecVersion int
	// InBox is the held Box the task was started in, empty for none, and for a task whose Box was deleted. It is set when
	// the task is made and never changes.
	InBox TaskID
	// Host is the host the person who started the task asked for, empty for none. It never changes.
	Host RunnerID
	// ArmRun is the id of the task its Try started, which is the task's own id for that task. It is empty for a task no
	// Try measures. It is set when the task is made and never changes.
	ArmRun TaskID
	// Repos are the repositories the task reaches on its forge, with what its spec, or its starter for one run, granted.
	Repos []TaskRepo
	// OwnsNoRepo is set on a task a chat thread started on no repository of its own: Repo is then the organisation home,
	// whose settings do not govern it, and it reaches only the repositories Repos name. Only the start of a RouteThread
	// mention sets it, and it never changes.
	OwnsNoRepo bool
	// Experiments names each settings experiment the task is in and its arm; its lock copies them at first start.
	Experiments map[string]string
	State       State
	// Awaits is what a waiting task waits for. It is the zero value on a task in any other state.
	Awaits  Awaits
	Version int64
	// Ref and Commit are what the task checks out, from its event: the ref fetched first and the commit. Both are
	// empty on a task that checks out its repository's default branch.
	Ref      string
	Commit   Commit
	Runner   RunnerID
	Run      int64
	Gen      int64
	LastSeq  int64
	Deadline time.Time
	// IdleUntil is when a free-prompt task whose agent's turn ended cleanly with nothing published goes to done, as
	// ReasonIdleDone says. It is zero while the agent works and on any other task.
	// On a task that waits for a person it is when the task gives up its slot, as ParkAfter says.
	IdleUntil time.Time
	// StuckUntil is when a task an event started fails at a terminal prompt nobody can be told of, zero when none holds it.
	StuckUntil time.Time
	KeepUntil  time.Time
	Failure    string
	// TokenOwner is the fallback person on a task an event started.
	TokenOwner Person
	// InThread tells a task a chat thread started, the one conversation of that thread. It is set when the task is made
	// and never changes.
	InThread bool
	// Heard is the newest report of its agent's session that a thread's task took, as a place in the session's order: the
	// end of turn n is 2n, and the agent working after n ended turns is 2n+1. A report at or below it is late or repeated,
	// and changes nothing. A new run starts it at nothing, as its session counts its turns from one again.
	Heard int64
	// PersonWaits tells that a person waits on the task, as StartedFrom.PersonWaits decided when it was made, or a message
	// reopened it since. The queue starts the tasks a person waits on before the others.
	PersonWaits bool
	// SelfWake is how far the task went in taking back its slot by itself since a person's last input to it.
	SelfWake SelfWake
	// SelfAskEnd is the end the task's own ask for its slot set aside, which a withdrawn ask puts back.
	SelfAskEnd time.Time
	// RunUntil is the run's deadline: the one the task got when it last ran on a person's input or its start. A turn its
	// agent began by itself does not move it, so a command that runs holds the slot no later than it.
	RunUntil time.Time
	// Commands are the Box commands of the task's run that outlived the call that started them, as its runner told them.
	Commands  []Command
	CreatedAt time.Time
	EndedAt   time.Time
}

// IdleDone is how long a free-prompt task waits, after a clean turn end with nothing published, for its agent to work
// again before it is done.
const IdleDone = 30 * time.Minute

// IdleEnd is how long a threaded task stays idle, with no message to it, before it is done.
const IdleEnd = 24 * time.Hour

// IdleEnded tells a thread's task that is done because it sat idle for IdleEnd, not because a person ended it.
// The sweep that ended it sets no reason on the task, but an idle wait's deadline is IdleEnd after it began, so a task
// that ended at its deadline ran out its wait, and one a person ended before it did not.
func (t Task) IdleEnded() bool {
	return t.InThread && t.State == Done && !t.Deadline.IsZero() && !t.EndedAt.Before(t.Deadline)
}

// Due tells whether the time-limit sweep moves the task now: a running or waiting task past its deadline, a running
// one past its idle time or its time at a terminal prompt, or one that waited for a person long enough to give up its slot.
func (t Task) Due(now time.Time) bool {
	switch t.State {
	case Waiting:
		return reached(t.Deadline, now) || t.ParkDue(now)
	case Running:
		return reached(t.Deadline, now) || reached(t.IdleUntil, now) || reached(t.StuckUntil, now)
	case Queued, Starting, Delivering, Done, Failed, Unanswered, Superseded, Cancelled:
	}
	return false
}

func reached(at, now time.Time) bool { return !at.IsZero() && !now.Before(at) }

// RunByHand tells whether a person started the task by running its spec with Run, which an event task records by the
// person's name where a webhook's or a schedule's has the event prefix.
func (t Task) RunByHand() bool {
	return t.Spec != nil && t.Event != nil && t.StartedBy.Kind() != PersonEvent
}

// Answers tells whether the task posts its result back to its event, which it does when the event's source is
// answerable and the task is neither a draft nor measured by a Try.
func (t Task) Answers(answerable map[EventSource]bool) bool {
	return t.Event != nil && t.DraftOf == "" && !t.Measured() && answerable[t.Event.Source]
}

func (t Task) Flow(answerable map[EventSource]bool) Flow {
	switch {
	case t.InThread:
		return Threaded
	case t.Event == nil:
		return Plain
	case t.Answers(answerable):
		return Answering
	}
	return Evented
}

// TaskKey is unique among tasks an event started, and each spec that hears an event has its own.
type TaskKey struct {
	Repo   Repo
	Spec   SpecName
	Source EventSource
	Group  EventGroup
	Rev    Revision
}

func (t Task) Key() (TaskKey, bool) {
	if t.Event == nil || t.Spec == nil {
		return TaskKey{}, false
	}
	return TaskKey{Repo: t.Repo, Spec: t.Spec.Name, Source: t.Event.Source, Group: t.Event.Group, Rev: t.Event.Rev}, true
}
