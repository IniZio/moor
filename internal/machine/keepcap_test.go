package machine

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (k *keepRig) noteTexts(id domain.TaskID) []string {
	var out []string
	for _, r := range k.mem.Events(id) {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			out = append(out, n.Text)
		}
	}
	return out
}

func (k *keepRig) wantNotedOnce(t *testing.T, id domain.TaskID, why string) {
	t.Helper()
	notes := k.noteTexts(id)
	if n := slices.Index(notes, why); n < 0 || slices.Contains(notes[n+1:], why) {
		t.Errorf("%s has notes %q, want %q once over two ticks", id, notes, why)
	}
}

func (k *keepRig) wantNotNoted(t *testing.T, id domain.TaskID, why string) {
	t.Helper()
	if slices.Contains(k.noteTexts(id), why) {
		t.Errorf("%s, which the machine keeps, was noted released", id)
	}
}

func (k *keepRig) releaseNotes(id domain.TaskID) []string {
	var out []string
	for _, n := range k.noteTexts(id) {
		if phase, _ := domain.NotePhase(n); phase == domain.PhaseReleased {
			out = append(out, n)
		}
	}
	return out
}

// The fake runner lists a released task on, as one the release did not reach does, so each tick releases it again.
func TestATaskTheCapReleasedGetsOneReleaseNoteOverTicksTheReleaseDidNotReach(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.KeepEnded = 1
	for _, id := range []domain.TaskID{"t1", "t2"} {
		k.taskOn(id)
		k.end(id)
		k.clock.Advance(time.Minute)
	}
	k.reconcile()
	k.reconcile()
	k.reconcile()
	if notes := k.releaseNotes("t1"); len(notes) != 1 {
		t.Errorf("t1 has release notes %q, want one", notes)
	}
	if got := k.load("t1"); got.Kept(k.clock.Now(), false) {
		t.Errorf("t1 keeps until %v after the cap released it", got.KeepUntil)
	}
}

func TestAMachineHoldingMoreEndedTasksThanItKeepsReleasesTheEarliestEndedWithANoteSayingWhy(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.KeepEnded = 2
	for _, id := range []domain.TaskID{"t1", "t2", "t3", "t4"} {
		k.taskOn(id)
		k.end(id)
		k.clock.Advance(time.Minute)
	}
	k.taskOn("t5")
	k.reconcile()
	k.reconcile()
	if got, want := slices.Compact(slices.Sorted(slices.Values(k.link.rels))), []string{"t1", "t2"}; !slices.Equal(got, want) {
		t.Fatalf("released %v, want the two that ended earliest, %v, and never the running t5", k.link.rels, want)
	}
	const why = "containers released: the machine keeps its 2 most recent ended tasks"
	for _, id := range []domain.TaskID{"t1", "t2"} {
		k.wantNotedOnce(t, id, why)
	}
	for _, id := range []domain.TaskID{"t3", "t4", "t5"} {
		k.wantNotNoted(t, id, why)
	}
	if k.link.count(wire.KindTaskStop) != 0 {
		t.Error("a task over the cap was stopped, not released")
	}
	if got := k.load("t5"); got.State != domain.Running {
		t.Errorf("the running task is %s, want it running", got.State)
	}
}
