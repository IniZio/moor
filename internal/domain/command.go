package domain

import (
	"fmt"
	"slices"
	"time"
)

// CommandPhase is where a Box command that outlived the call that started it stands, as its task last heard: running,
// or one of its ends. Its runner tells each phase but CommandLost, which the portal sets when the link to the runner drops.
type CommandPhase string

const (
	CommandRunning CommandPhase = "running"
	CommandEnded   CommandPhase = "ended"
	CommandKilled  CommandPhase = "killed"
	CommandGone    CommandPhase = "gone"
	// CommandLost is a running command whose runner's link dropped, or whose Box moor stopped: it holds nothing until its
	// runner says it runs.
	CommandLost CommandPhase = "lost"
	// CommandCut is a running command whose Box moor stopped at the run's deadline. It holds nothing and is owed to no
	// one, and no line of the Box moor stopped moves it. It reads as killed once the task's Boxes run again.
	CommandCut CommandPhase = "cut"
)

// commandEnds are the ends of a command its runner tells, each with the words its told line says it in.
var commandEnds = map[CommandPhase]func(code int) string{
	CommandEnded:  func(code int) string { return fmt.Sprintf("ended with exit code %d", code) },
	CommandKilled: func(int) string { return "was stopped" },
	CommandGone:   func(int) string { return "is gone" },
}

// ParseCommandPhase reads a phase a runner tells. CommandLost is the portal's own and never read.
func ParseCommandPhase(s string) (CommandPhase, bool) {
	p := CommandPhase(s)
	_, end := commandEnds[p]
	return p, end || p == CommandRunning
}

// Command is exec N of a task's Box, in the task's run Run, that outlived the call that started it. Code is its exit
// code once it ended. Owed is set on an end its agent is to be told of, as it ended while the agent was in no turn, until
// the line went out.
type Command struct {
	Run   int64        `json:"run"`
	Box   BoxName      `json:"box"`
	N     int          `json:"n"`
	Phase CommandPhase `json:"phase"`
	Code  int          `json:"code,omitempty"`
	Owed  bool         `json:"owed,omitempty"`
}

func (c Command) same(o Command) bool { return c.Run == o.Run && c.Box == o.Box && c.N == o.N }

// Ended tells a command its runner said ended, was killed or is gone: an end that stands, which no later line moves.
func (c Command) Ended() bool {
	_, end := commandEnds[c.Phase]
	return end
}

// LineID names the line that tells the agent of c's end, so its runner types it once however often it is sent.
func (c Command) LineID() string { return fmt.Sprintf("exec-ended@%d/%s/%d", c.Run, c.Box, c.N) }

// CommandEndPrefix starts the line moor types to the agent of a command's end.
const CommandEndPrefix = "moor: exec "

// Line is what moor types to the agent of c's end, in moor's fixed words alone: nothing of the command or its output.
func (c Command) Line() string {
	return CommandEndPrefix + fmt.Sprintf("%d in Box %s %s. box_exec's wait returns its output.", c.N, c.Box, commandEnds[c.Phase](c.Code))
}

// next is c after its runner told heard of it: a running or lost command takes any phase its runner tells, with its
// code and whether its end is owed, and an end stands. It is false when nothing changes.
func (c Command) next(heard Command) (Command, bool) {
	if c.Ended() || c.Phase == CommandCut || c.Phase == heard.Phase {
		return c, false
	}
	c.Phase, c.Code, c.Owed = heard.Phase, heard.Code, heard.Owed
	return c, true
}

// HeardCommand is t with what its runner told of command c: a new running command, or a known one in the phase c has.
// A repeat, or a line after the command's end, changes nothing and is false.
func (t Task) HeardCommand(c Command) (Task, bool) {
	i := slices.IndexFunc(t.Commands, c.same)
	if i < 0 {
		t.Commands = append(slices.DeleteFunc(slices.Clone(t.Commands), func(o Command) bool { return o.Run != c.Run }), c)
		return t, true
	}
	next, changed := t.Commands[i].next(c)
	if changed {
		t.Commands = slices.Clone(t.Commands)
		t.Commands[i] = next
	}
	return t, changed
}

// CommandsLost is t with each of its running commands lost, as the link to its runner dropped, and false when none ran.
func (t Task) CommandsLost() (Task, bool) { return t.commandsMoved(CommandRunning, CommandLost) }

// CommandsCut is t with each of its running commands cut, as moor stops its Boxes at the run's deadline.
func (t Task) CommandsCut() Task {
	t, _ = t.commandsMoved(CommandRunning, CommandCut)
	return t
}

// commandsMoved is t with each command in phase from moved to phase to, and false when none was in from.
func (t Task) commandsMoved(from, to CommandPhase) (Task, bool) {
	cs, moved := slices.Clone(t.Commands), false
	for i := range cs {
		if cs[i].Phase == from {
			cs[i].Phase, moved = to, true
		}
	}
	t.Commands = cs
	return t, moved
}

// BoxesRun tells a task whose Boxes moor keeps up: one that starts, runs or delivers, and a wait that holds its slot.
// moor stops them in every other state, so no command runs there.
func (t Task) BoxesRun() bool {
	switch t.State {
	case Starting, Running, Delivering:
		return true
	case Waiting:
		return t.Awaits.HoldsSlot()
	case Queued, Done, Failed, Unanswered, Superseded, Cancelled:
	}
	return false
}

// CommandsSettled is t with its commands as the state it is in allows: where moor stopped its Boxes, as a park, a stop,
// an end or a move to another machine does, a running command is lost, and where they run again a cut one was killed.
// Every write of a task passes through it, so only a new running line from its runner runs a command again.
func (t Task) CommandsSettled() Task {
	if t.BoxesRun() {
		t, _ = t.commandsMoved(CommandCut, CommandKilled)
		return t
	}
	t, _ = t.commandsMoved(CommandRunning, CommandLost)
	return t
}

// CommandRunsWords say an idle task one of whose commands runs, on its page and its thread's status line.
const CommandRunsWords = "Running a command in its Box"

// CommandRuns tells a task one of whose commands of its run runs.
func (t Task) CommandRuns() bool {
	return slices.ContainsFunc(t.Commands, func(c Command) bool { return c.Run == t.Run && c.Phase == CommandRunning })
}

// CommandHolds tells a task that keeps its slot and Boxes past its turn's end for a command that runs: until the run's
// deadline, RunUntil. A task with none, as one from before run deadlines has, holds nothing for a command.
func (t Task) CommandHolds(now time.Time) bool {
	return t.CommandRuns() && !t.RunUntil.IsZero() && now.Before(t.RunUntil)
}

// CommandOutlivesRun tells a task one of whose commands runs past the run's deadline, which moor stops it at.
func (t Task) CommandOutlivesRun(now time.Time) bool {
	return t.CommandRuns() && reached(t.RunUntil, now)
}

// CutWords say an idle task that gave up its slot at the run's deadline with a command still running, on its page and
// its thread's status line.
const CutWords = "Stopped at its time limit with a command still running"

// CutAtLimit tells an idle task that gave up its slot at its run's deadline with a command of its run still running.
func (t Task) CutAtLimit() bool {
	return t.State == Waiting && t.Awaits == AwaitsIdleParked &&
		slices.ContainsFunc(t.Commands, func(c Command) bool { return c.Run == t.Run && c.Phase == CommandCut })
}

// CutNote is the note of a task moor stopped at its run's deadline, limit long, with a command still running in its Box:
// what a person, and the agent's later turn, read of it.
func CutNote(limit time.Duration) string {
	return "Stopped at its time limit of " + limitWords(limit) + " with a command still running in its Box."
}

// limitWords words a time limit in whole hours, or else in minutes.
func limitWords(d time.Duration) string {
	n, unit := int(d/time.Minute), "minute"
	if d%time.Hour == 0 {
		n, unit = int(d/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// OwedCommands are the ends of t's run its agent is still to be told of.
func (t Task) OwedCommands() []Command {
	var out []Command
	for _, c := range t.Commands {
		if c.Run == t.Run && c.Owed {
			out = append(out, c)
		}
	}
	return out
}

// CommandTold is t with the line of c's end gone out, and false when it was not owed.
func (t Task) CommandTold(c Command) (Task, bool) {
	i := slices.IndexFunc(t.Commands, c.same)
	if i < 0 || !t.Commands[i].Owed {
		return t, false
	}
	t.Commands = slices.Clone(t.Commands)
	t.Commands[i].Owed = false
	return t, true
}
