package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ReviveAgainWithin is how soon after a revive another exit fails the task, so a crashing desk is not started forever.
const ReviveAgainWithin = 10 * time.Minute

// PartState is how a container of a task is. PartUp is also a state no tick acts on, such as restarting; PartExited is
// what a reboot leaves, which docker start brings back as it was; Docker starts no PartDead container again.
type PartState uint8

const (
	PartUp PartState = iota
	PartExited
	PartDead
	PartMissing
)

// ListedPart is a part as its host lists it, Finished its last exit and Revived its start by moor's newest revive of it.
type ListedPart struct {
	Name     string
	State    PartState
	Code     int
	Finished time.Time
	Revived  time.Time
}

// exitedAgain says p exited within ReviveAgainWithin of the start moor's newest revive of it gave it, and how long after.
func (p ListedPart) exitedAgain() (time.Duration, bool) {
	since := p.Finished.Sub(p.Revived)
	return since, !p.Revived.IsZero() && since >= 0 && since < ReviveAgainWithin
}

// ErrDockerDown says the host's Docker did not answer, as one that is stopping, rather than refusing what it was asked.
var ErrDockerDown = errors.New("the host's Docker is not answering")

type ReviveStep uint8

const (
	ReviveNothing ReviveStep = iota
	ReviveStart
	ReviveFail
)

// Revival is what a tick does, with the reason of a ReviveFail.
type Revival struct {
	Step   ReviveStep
	Reason string
}

// Revive decides from what the runner lists of t's parts. Boxes do not count: a stopped Box starts on the next
// command. A task whose every down part exited is started again, unless one of them exited again soon after moor
// started it, or t is past its deadline, which the time limit ends. A part gone or dead, or a runner that cannot
// revive, fails the task as before revives.
func Revive(t Task, parts []ListedPart, now time.Time, runnerRevives bool) Revival {
	if !t.State.HasSession() {
		return Revival{}
	}
	var down []ListedPart
	for _, p := range parts {
		if _, box := BoxOfPart(p.Name); !box && p.State != PartUp {
			down = append(down, p)
		}
	}
	switch {
	case len(down) == 0:
		return Revival{}
	case !runnerRevives || slices.ContainsFunc(down, func(p ListedPart) bool { return p.State != PartExited }):
		return Revival{Step: ReviveFail, Reason: lostWords(down)}
	}
	switch again, since := exitedAgain(down); {
	case len(again) > 0:
		return Revival{Step: ReviveFail, Reason: againWords(again, since)}
	case reached(t.Deadline, now):
		return Revival{}
	}
	return Revival{Step: ReviveStart}
}

// exitedAgain is each of down that exited again, with the longest time any ran after moor started it.
func exitedAgain(down []ListedPart) ([]ListedPart, time.Duration) {
	var again []ListedPart
	var since time.Duration
	for _, p := range down {
		if d, ok := p.exitedAgain(); ok {
			again, since = append(again, p), max(since, d)
		}
	}
	return again, since
}

func lostWords(down []ListedPart) string {
	words := make([]string, len(down))
	for i, p := range down {
		words[i] = fmt.Sprintf("the %s container exited with code %d", p.Name, p.Code)
		if p.State == PartMissing {
			words[i] = "the " + p.Name + " container is gone"
		}
	}
	return strings.Join(words, ", ")
}

func againWords(down []ListedPart, since time.Duration) string {
	it := "it"
	if len(down) > 1 {
		it = "them"
	}
	words := make([]string, len(down))
	for i, p := range down {
		words[i] = fmt.Sprintf("the %s container exited with code %d again", p.Name, p.Code)
	}
	return strings.Join(words, ", ") + ", " + minutesWords(since) + " after moor started " + it + " again"
}

func minutesWords(d time.Duration) string {
	switch n := int(d / time.Minute); n {
	case 0:
		return "under a minute"
	case 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", n)
	}
}

const (
	revivedResumed = "its machine restarted; the agent's session was resumed"
	revivedSummary = "its machine restarted; the agent started again from a written summary of this conversation"
	revivedTurnCut = "; its turn was cut"
)

// RevivedWords is a PhaseRevived note's detail: summary is the runner's word that the agent started on the written
// summary. It says how the agent started and a cut turn, so the line owed reads from the note alone.
func RevivedWords(summary, midTurn bool) string {
	words := revivedResumed
	if summary {
		words = revivedSummary
	}
	if midTurn {
		words += revivedTurnCut
	}
	return words
}

// RevivalUnnoted says a revive the runner lists at revived, by its clock, has no note: the newest one, at noted, is from
// an earlier revive, which went in at least ReviveAgainWithin before. Half of it allows for the two clocks.
func RevivalUnnoted(noted, revived time.Time) bool {
	return noted.Before(revived.Add(-ReviveAgainWithin / 2))
}

// RevivedMidTurn tells a task whose session a revive cuts off mid-turn.
func (t Task) RevivedMidTurn() bool { return t.State == Running || t.InTurn() }

// RevivedOpening opens the line moor types to an agent whose turn a revive cut.
const RevivedOpening = "moor: the machine restarted at "

func revivedLine(at time.Time, resumed bool) string {
	how := "your session was resumed"
	if !resumed {
		how = "you started again from a written summary of this conversation"
	}
	return RevivedOpening + at.UTC().Format("15:04") + " UTC and " + how + ", which cut your turn. Every Box stopped with its files kept and its processes gone: box_start before a command, check what your last command left, then carry on."
}

// RevivedOwed is the line owed since the newest PhaseRevived note of rows, false when it cut no turn or the line went out.
func RevivedOwed(run int64, rows []EventRow) (id, line string, owed bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		var n NoteData
		if rows[i].Kind != KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		phase, detail := NotePhase(n.Text)
		if phase != PhaseRevived {
			continue
		}
		if !strings.HasSuffix(detail, revivedTurnCut) {
			return "", "", false
		}
		id = fmt.Sprintf("revived-%d-%d", run, rows[i].Seq)
		return id, revivedLine(rows[i].At, strings.HasPrefix(detail, revivedResumed)), !LinesOut(rows[i+1:])[id]
	}
	return "", "", false
}
