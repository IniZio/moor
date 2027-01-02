package task_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// prepareRuns is a Prepare task whose agent asked for its main Box, with the notes its runner then sent.
func (h *harness) prepareRuns(notes ...string) domain.TaskID {
	h.t.Helper()
	id := h.id("prepare")
	h.ok(h.svc.StartPrepare(h.ctx(), domain.PrepareStart{ID: id, Repo: h.repo, Commit: "c1", By: "ann", Prompt: "prepare", Mark: domain.Prepare{Machine: "r1", Key: "k1", Setup: "make setup"}}))
	h.running(id)
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxStarting}))
	for _, n := range notes {
		h.ok(h.report(id, task.Report{Kind: task.Noted, Text: n}))
	}
	return id
}

func TestAPrepareTaskEndsAsItsRowsSaySetupDid(t *testing.T) {
	running := domain.NoteText(domain.PhaseSetupRunning, "make setup")
	worked := domain.NoteText(domain.PhaseSetup, "make setup\nready")
	failed := domain.NoteText(domain.PhaseSetupFailed, "make setup\nE: no package left-pad")
	var long []string
	for i := range 600 {
		long = append(long, domain.NoteText(domain.PhaseSetupRunning, fmt.Sprintf("make setup\nstep %d", i)))
	}
	ends := map[string]func(*harness, domain.TaskID){
		"a publish": func(h *harness, id domain.TaskID) { h.publish(id, "d1") },
		"a person":  func(h *harness, id domain.TaskID) { h.ok(h.svc.End(h.ctx(), id)) },
		"idle time": func(h *harness, id domain.TaskID) {
			h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1}))
			h.advance(domain.IdleDone)
			h.ok(h.svc.TimeLimit(h.ctx(), id))
		},
	}
	for name, c := range map[string]struct {
		notes   []string
		state   domain.State
		failure string
	}{
		"setup worked":                 {[]string{running, worked}, domain.Done, ""},
		"setup worked after many rows": {append(long, worked), domain.Done, ""},
		"setup failed":                 {[]string{running, failed}, domain.Failed, "setup failed\n\nmake setup\nE: no package left-pad"},
		"setup never ran":              {nil, domain.Failed, domain.ReasonSetupUnknown},
		"setup did not end":            {[]string{running}, domain.Failed, domain.ReasonSetupUnknown},
	} {
		for by, end := range ends {
			t.Run(name+", ended by "+by, func(t *testing.T) {
				h := newHarness(t)
				id := h.prepareRuns(c.notes...)
				end(h, id)
				if got := h.get(id); got.State != c.state || got.Failure != c.failure {
					t.Errorf("the task is %s with failure %q, want %s with %q", got.State, got.Failure, c.state, c.failure)
				}
			})
		}
	}
}

// A deploy drops the host's link and starts a new portal, which holds nothing of the setup but its rows.
func TestAPrepareTaskWhoseHostRelinkedAfterSetupStillEndsAsSetupDid(t *testing.T) {
	for note, want := range map[string]domain.State{domain.PhaseSetup: domain.Done, domain.PhaseSetupFailed: domain.Failed} {
		before := newHarness(t)
		id := before.prepareRuns(domain.NoteText(note, "make setup"))
		after := newHarnessOn(t, before.mem, nil)
		after.ok(after.report(id, task.Report{Kind: task.CommandsLost}))
		after.publish(id, "d1")
		if got := after.get(id); got.State != want {
			t.Errorf("after %q and a relink the task is %s (%q), want %s", note, got.State, got.Failure, want)
		}
	}
}

func TestATaskThatPreparesNothingEndsDoneWithNoSetup(t *testing.T) {
	h := newHarness(t)
	id := h.person()
	h.running(id)
	h.publish(id, "d1")
	if got := h.get(id); got.State != domain.Done || strings.Contains(got.Failure, "setup") {
		t.Errorf("the task is %s (%q)", got.State, got.Failure)
	}
}
