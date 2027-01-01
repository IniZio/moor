package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// line is what a person typed to an ended task, held for its next start.
func line(by domain.Person, text string) domain.MessageData {
	return domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped, ID: "line-" + text, Held: domain.HeldStart}
}

// lastNote is the text of the task's newest note row.
func lastNote(h *harness, id domain.TaskID) string {
	h.t.Helper()
	rows := h.mem.Events(id)
	for i := len(rows) - 1; i >= 0; i-- {
		var n domain.NoteData
		if rows[i].Kind == domain.KindNote && json.Unmarshal(rows[i].Data, &n) == nil {
			return n.Text
		}
	}
	return ""
}

// released ends the keep window of an ended task and records its containers released, as the machine does.
func (h *harness) released(id domain.TaskID) {
	h.t.Helper()
	h.advance(cfg.KeepWindow)
	h.ok(h.svc.Released(h.ctx(), id))
}

func TestAMessageReopensADoneTaskWhoseContainersAreGoneAndItsSecondRunEndsOnItsTurn(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	h.released(id)
	h.ok(h.svc.Reopen(h.ctx(), id, line("mia", "also add a test")))
	got := h.get(id)
	if got.State != domain.Queued || !got.EndedAt.IsZero() || !got.KeepUntil.IsZero() {
		t.Fatalf("after the message: %s, ended %v, kept until %v; want queued with no end", got.State, got.EndedAt, got.KeepUntil)
	}
	want := []domain.HeldLine{{ID: "line-also add a test", Text: "also add a test", Waits: domain.HeldStart}}
	if held := domain.HeldLines(h.mem.Events(id)); !slices.Equal(held, want) {
		t.Errorf("held for the start %+v, want %+v", held, want)
	}
	if note := lastNote(h, id); note != domain.NoteText(domain.PhaseReopened, "mia") {
		t.Errorf("last note %q, want who reopened it", note)
	}
	h.running(id)
	if got := h.get(id); got.State != domain.Running || got.Run != 2 {
		t.Fatalf("the second start: %s run %d, want running run 2", got.State, got.Run)
	}
	h.turnEnded(id, 1)
	if got := h.get(id); got.State != domain.Done {
		t.Errorf("the first turn of the second run left the task %s, want done", got.State)
	}
}

func TestAMessageReopensAFailedTaskWhoseContainersAreGone(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Failed)
	h.released(id)
	h.ok(h.svc.Reopen(h.ctx(), id, line("mia", "try again")))
	if got := h.get(id); got.State != domain.Queued || got.Failure != "" {
		t.Errorf("after the message: %s, failure %q; want queued with no failure", got.State, got.Failure)
	}
}

func TestAMessageDoesNotReopenAKeptOrCancelledTask(t *testing.T) {
	h := newHarness(t)
	kept := h.doneAfterTurn(domain.Plain)
	cancelled := h.reach(domain.Plain, domain.Cancelled)
	h.advance(cfg.KeepWindow)
	h.ok(h.svc.Released(h.ctx(), kept))
	stillKept := h.doneAfterTurn(domain.Plain)
	for id, want := range map[domain.TaskID]domain.State{stillKept: domain.Done, cancelled: domain.Cancelled} {
		before := len(h.mem.Events(id))
		if _, err := h.svc.Reopen(h.ctx(), id, line("mia", "go on")); !refused(err) {
			t.Errorf("%s: err %v, want a refusal", id, err)
		}
		if got := h.get(id); got.State != want || len(h.mem.Events(id)) != before {
			t.Errorf("%s: %s with %d rows, want %s with %d", id, got.State, len(h.mem.Events(id)), want, before)
		}
	}
}

func TestAReopenWhenTheStarterHasNoAgentKeyNowIsRefusedAndMovesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.id("person")
	h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: id, Repo: h.repo, Prompt: "look at it", By: "ann", Harness: "claude"}))
	h.running(id)
	h.publish(id, "d1")
	h.turnEnded(id, 1)
	h.released(id)
	strict := cfg
	strict.OwnKey = keyless
	svc := task.New(h.mem, h.clock, strict)
	before := len(h.mem.Events(id))
	var gone *domain.KeyGoneError
	if _, err := svc.Reopen(context.Background(), id, line("bob", "go on")); !errors.As(err, &gone) || gone.Holder != "ann" {
		t.Fatalf("a reopen without the starter's key: %v", err)
	}
	if got := h.get(id); got.State != domain.Done || len(h.mem.Events(id)) != before {
		t.Errorf("the refused reopen left %s with %d rows, want done with %d", got.State, len(h.mem.Events(id)), before)
	}
}

func TestASecondRunNotesTheStepsTheFirstRunNotedToo(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	desk := domain.NoteText(domain.PhaseDesk, "m-1")
	h.ok(h.report(id, task.Report{Kind: task.Noted, Text: desk}))
	h.released(id)
	h.ok(h.svc.Reopen(h.ctx(), id, line("mia", "also add a test")))
	h.running(id)
	if out := h.ok(h.report(id, task.Report{Kind: task.Noted, Text: desk})); len(out.Events) != 1 {
		t.Fatalf("the second run's desk note wrote %v, want its own row", kinds(out.Events))
	}
	if again := h.ok(h.report(id, task.Report{Kind: task.Noted, Text: desk})); len(again.Events) != 0 {
		t.Fatalf("the second run's desk note sent again wrote %v", kinds(again.Events))
	}
}
