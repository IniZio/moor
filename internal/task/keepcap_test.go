package task_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// releaseNotes counts the task's notes that say its containers were released, for whatever reason.
func releaseNotes(h *harness, id domain.TaskID) int {
	n := 0
	for _, r := range h.mem.Events(id) {
		var d domain.NoteData
		if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(d.Text); phase == domain.PhaseReleased {
			n++
		}
	}
	return n
}

func TestATaskTheCapReleasedIsNoLongerKept(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Done)
	h.ok(h.svc.ReleasedOverCap(h.ctx(), id, 2))
	if got := h.get(id); got.Kept(h.clock.Now(), false) || got.State != domain.Done {
		t.Fatalf("task = %+v, want done and no longer kept", got)
	}
}

func TestASteerOnATaskTheCapReleasedIsRefusedAsAfterItsWindow(t *testing.T) {
	capped := newHarness(t)
	a := capped.reach(domain.Plain, domain.Done)
	capped.ok(capped.svc.ReleasedOverCap(capped.ctx(), a, 2))
	_, capErr := capped.svc.Steer(capped.ctx(), a)

	windowed := newHarness(t)
	b := windowed.reach(domain.Plain, domain.Done)
	windowed.advance(cfg.KeepWindow)
	_, windowErr := windowed.svc.Steer(windowed.ctx(), b)

	if !refused(capErr) || !refused(windowErr) {
		t.Fatalf("cap: %v, window: %v, want both refused", capErr, windowErr)
	}
	if got, want := strings.ReplaceAll(capErr.Error(), string(a), "#"), strings.ReplaceAll(windowErr.Error(), string(b), "#"); got != want {
		t.Errorf("cap refusal %q, window refusal %q", got, want)
	}
}

func TestACapReleaseRepeatedOnTheNextTickWritesNoSecondNote(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Done)
	h.ok(h.svc.ReleasedOverCap(h.ctx(), id, 2))
	again := h.ok(h.svc.ReleasedOverCap(h.ctx(), id, 2))
	window := h.ok(h.svc.Released(h.ctx(), id))
	if len(again.Events) != 0 || len(window.Events) != 0 || releaseNotes(h, id) != 1 {
		t.Errorf("repeats wrote %d and %d rows, the task has %d release notes, want 1", len(again.Events), len(window.Events), releaseNotes(h, id))
	}
}

func TestTheCapDoesNotReleaseAReopenedTask(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Done)
	h.reopen(id)
	if _, err := h.svc.ReleasedOverCap(h.ctx(), id, 2); !refused(err) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if got := h.get(id); got.State != domain.Running || !got.KeepUntil.IsZero() || releaseNotes(h, id) != 0 {
		t.Errorf("task = %+v with %d release notes, want it running, untouched", got, releaseNotes(h, id))
	}
}
