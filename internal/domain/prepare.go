package domain

import (
	"cmp"
	"strings"
	"time"
)

// Prepare marks a task whose main Box may save a warm state: the machine it is pinned to, the key of the row it fills
// and the setup command that key was read with. Only a task on a default branch that no event started has one.
type Prepare struct {
	Machine RunnerID `json:"machine"`
	Key     string   `json:"key"`
	Setup   string   `json:"setup"`
	// Asked is the thread task whose Apply of a setup line queued this Prepare, empty for any other. The thread is told
	// how the Prepare ended, once.
	Asked TaskID `json:"asked,omitempty"`
}

// PrepareStart is the task that prepares a repository at Commit, the default branch head its key was read at.
type PrepareStart struct {
	ID     TaskID
	Repo   Repo
	Commit Commit
	By     Person
	Prompt string
	Mark   Prepare
}

func (t Task) MaySave() bool { return t.Prepare != nil && t.Event == nil && t.Ref == "" }

// The phases of a state a Prepare task makes. From WarmChecking it goes to WarmReady, which offers it to other tasks,
// and from each of them it may fail.
const (
	WarmPreparing WarmPhase = "preparing"
	WarmSaving    WarmPhase = "saving"
	WarmChecking  WarmPhase = "checking"
)

var prepareNext = map[WarmPhase]WarmPhase{WarmPreparing: WarmSaving, WarmSaving: WarmChecking, WarmChecking: WarmReady}

func (p WarmPhase) Preparing() bool { return prepareNext[p] != "" }

func (p WarmPhase) UnderWay() bool { return p == WarmBuilding || p.Preparing() }

// PrepareStep is how the phase From of a state ended: well, or with a Failure. State is what a save made.
type PrepareStep struct {
	From    WarmPhase
	State   WarmState
	Output  string
	Failure string
}

// Prepared is the row after step s, and false when the row is past s.From, so a step told twice changes nothing.
func (w WarmRow) Prepared(s PrepareStep, now time.Time) (WarmRow, bool) {
	if !w.Phase.Preparing() || w.Phase != s.From {
		return w, false
	}
	if s.Output != "" {
		w.Output = OutputTail(s.Output)
	}
	if s.Failure != "" {
		w.Phase, w.Failure, w.EndedAt = WarmFailed, s.Failure, now
		w.Image, w.Volume, w.ImageBytes, w.BuiltAt = "", "", 0, time.Time{}
		return w, true
	}
	if w.Phase == WarmSaving {
		w.Image, w.Volume, w.ImageBytes, w.BuiltAt = s.State.Image, s.State.Volume, s.State.ImageBytes, s.State.BuiltAt
	}
	if w.Phase = prepareNext[w.Phase]; w.Phase == WarmReady {
		w.EndedAt = now
	}
	return w, true
}

// PrepareEndedLine is the line a thread's agent is typed when the Prepare its Apply queued ended with row as its state:
// ready, or failed with the first line of why, as the Repositories page shows it. link is the Prepare task's page.
func PrepareEndedLine(repo Repo, row WarmRow, link string) string {
	end := "ready"
	if row.Phase != WarmReady {
		reason := cutAtWord(strings.Join(strings.Fields(FirstLine(row.Failure)), " "), maxReason)
		end = "failed: " + cmp.Or(reason, "no reason was given")
	}
	line := "Prepare of " + repo.String() + " ended: " + end
	if link != "" {
		line += " (" + link + ")"
	}
	return line
}
