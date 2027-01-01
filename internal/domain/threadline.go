package domain

import "time"

// ThreadFacts are what a thread's status line reads of a task besides the task: when it is, and whether the task's model
// host answered that its usage limit is reached, with when it resets.
type ThreadFacts struct {
	Now time.Time
	// Limited is set while the task's model host refuses for its usage limit, and LimitUntil is when it resets, zero when
	// the host gave no time.
	Limited    bool
	LimitUntil time.Time
	// Stopped is set when a Box row of the task says stopped: a task whose Boxes only sleep lost nothing.
	Stopped bool
}

// lineRow is one row of lineWords: a place a task can be in that its thread's status line has words for.
type lineRow uint8

const (
	rowQueued lineRow = iota + 1
	rowStarting
	rowRunning
	rowLimited
	rowAsked
	rowAskedParked
	rowAskedForSlot
	rowStartedTasks
	rowIdle
	rowIdleParked
	rowCommandRuns
	rowCut
	rowSlotBack
	rowDone
	rowQuiet
	rowFailed
	rowUnanswered
	rowStopped
)

// lineSaying is a row's words, read from the facts that move them.
type lineSaying func(ThreadFacts) string

func plain(words string) lineSaying { return func(ThreadFacts) string { return words } }

// parked says asleep while no Box of a task that gave up its slot is stopped, and stopped once one is.
func parked(asleep, stopped string) lineSaying {
	return func(f ThreadFacts) string {
		if f.Stopped {
			return stopped
		}
		return asleep
	}
}

// Slack hands moor only a message that mentions its bot, so a line that tells a person how to go on says to mention it. The
// bot is named @moor here as its app is, since the status is built where the bot's user id is not at hand.
// lineWords is the one table of what a thread's status line says of a task, by the row it is in. A row of the table with
// no words, or a place of a task with no row, shows as an empty line, which a test of every state and every wait finds.
var lineWords = map[lineRow]lineSaying{
	rowQueued:       plain("Waiting for a free host slot"),
	rowStarting:     plain("Starting"),
	rowRunning:      plain("Running"),
	rowLimited:      limitedWords,
	rowAsked:        plain("Needs you"),
	rowAskedParked:  parked("Needs you", "Needs you. Its Boxes are stopped, and answering it, with its button or a mention of @moor here, starts them again"),
	rowAskedForSlot: plain("Needs you. It waits for a free host slot to carry on"),
	rowStartedTasks: plain("Waiting for the tasks it started"),
	rowIdle:         plain("Idle: mention @moor here to continue"),
	rowIdleParked:   parked("Idle: mention @moor here to continue", "Idle: its Boxes are stopped, and a mention of @moor here starts them again"),
	rowCommandRuns:  plain(CommandRunsWords),
	rowCut:          plain(CutWords + ": a mention of @moor here starts its Boxes again"),
	rowSlotBack:     plain("Waiting for a free host slot to carry on"),
	rowDone:         plain("done"),
	rowQuiet:        plain("Quiet"),
	rowFailed:       plain("failed"),
	rowUnanswered:   plain("unanswered"),
	rowStopped:      plain("stopped"),
}

func limitedWords(f ThreadFacts) string {
	if !f.LimitUntil.After(f.Now) {
		return "The agent reached its usage limit. Mention @moor here once it resets to continue"
	}
	return "The agent reached its usage limit until " + limitClock(f.LimitUntil, f.Now) + ". Mention @moor here after that time to continue"
}

// limitClock is the time a limit resets, as the task page says it: the hour in UTC, with the day when it is not today.
func limitClock(at, now time.Time) string {
	if at.UTC().Format(time.DateOnly) != now.UTC().Format(time.DateOnly) {
		return at.UTC().Format("2 Jan 15:04") + " UTC"
	}
	return at.UTC().Format("15:04") + " UTC"
}

// ThreadLine says where t is, in the few words its chat thread's status line shows beside the task's title. Every state
// has words, and so has every wait of a waiting task, as lineWords holds them.
func ThreadLine(t Task, f ThreadFacts) string {
	if say, ok := lineWords[lineRowOf(t, f.Limited)]; ok {
		return say(f)
	}
	return ""
}

// LineChanged tells whether the thread's line of a task that was was says other words of it now, by the task alone: a
// usage limit is a fact the task does not hold, which its note tells.
func LineChanged(was, now Task) bool {
	return lineRowOf(was, false) != lineRowOf(now, false)
}

// lineRowOf is the row of lineWords a task is in. A limit holds a running task alone: any other place of a task says
// what the task waits for before a limit would.
func lineRowOf(t Task, limited bool) lineRow {
	switch t.State {
	case Queued:
		return rowQueued
	case Starting:
		return rowStarting
	case Running:
		if limited {
			return rowLimited
		}
		return rowRunning
	case Delivering:
		return rowRunning
	case Waiting:
		switch {
		case t.Awaits == AwaitsIdle && t.CommandRuns():
			return rowCommandRuns
		case t.CutAtLimit():
			return rowCut
		}
		return waitingRow(t.Awaits)
	case Done:
		if t.IdleEnded() {
			return rowQuiet
		}
		return rowDone
	case Failed:
		return rowFailed
	case Unanswered:
		return rowUnanswered
	case Superseded, Cancelled:
		return rowStopped
	}
	return 0
}

// waitingRow is the row of a waiting task by what it waits for, each stage of a wait with its own words.
func waitingRow(a Awaits) lineRow {
	switch a {
	case AwaitsPerson:
		return rowAsked
	case AwaitsParked:
		return rowAskedParked
	case AwaitsSlotAsked:
		return rowAskedForSlot
	case AwaitsStarted:
		return rowStartedTasks
	case AwaitsIdle:
		return rowIdle
	case AwaitsIdleParked:
		return rowIdleParked
	case AwaitsSlot, AwaitsWoken:
		return rowSlotBack
	}
	return 0
}
