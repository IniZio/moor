package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const evidenceOnly = "tasks/pr-evidence.yaml"

// checkOf is the one check the fake GitHub holds.
func (r *hookRig) checkOf() githubtest.CheckRun {
	r.t.Helper()
	runs := r.fake.CheckRuns()
	if len(runs) != 1 {
		r.t.Fatalf("%d check runs, want 1: %+v", len(runs), runs)
	}
	return runs[0]
}

// notes counts the notes of a phase on a task.
func (r *hookRig) notes(id, phase string) int {
	r.t.Helper()
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	n := 0
	for _, row := range rows {
		if row.Kind != domain.KindNote {
			continue
		}
		var d domain.NoteData
		if err := json.Unmarshal(row.Data, &d); err == nil && strings.HasPrefix(d.Text, phase) {
			n++
		}
	}
	return n
}

func TestAPullRequestTaskShowsInTheChecksAtItsStartAndItsVerdictEndsTheCheck(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	got := r.checkOf()
	if got.Name != "moor / PR evidence" || got.HeadSHA != "5f0e2b19c4d7" || got.Status != "in_progress" || got.ExternalID != id || got.DetailsURL != "https://portal.example.test/tasks/"+id {
		t.Fatalf("check at start %+v", got)
	}
	r.running(id)
	if err := r.publish(id, "d1", "pass: 3 passed"); err != nil {
		t.Fatal(err)
	}
	got = r.checkOf()
	if got.Status != "completed" || got.Conclusion != "success" || got.Title != "3 passed" || got.DetailsURL != "https://results.example/pages/"+id {
		t.Errorf("check at the end %+v", got)
	}
}

func TestANewPushSkipsTheOlderCheckAndStartsAnotherOnTheNewCommit(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	first := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(first)
	r.hook("d-2", "synchronize", "a1b2c3d4e5f6")
	runs := r.fake.CheckRuns()
	if len(runs) != 2 {
		t.Fatalf("%d check runs: %+v", len(runs), runs)
	}
	if old := runs[0]; old.ExternalID != first || old.Status != "completed" || old.Conclusion != "skipped" || old.Title != "Superseded by a1b2c3d" {
		t.Errorf("older check %+v", old)
	}
	if next := runs[1]; next.HeadSHA != "a1b2c3d4e5f6" || next.Status != "in_progress" {
		t.Errorf("newer check %+v", next)
	}
}

func TestAnAppWithoutChecksWriteLeavesTheTaskAndItsCommentAloneAndSaysSoOnce(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	r.fake.DenyChecks(true)
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	if err := r.publish(id, "d1", "pass: 3 passed"); err != nil {
		t.Fatal(err)
	}
	if got := r.load(id); got.State != domain.Done || len(r.fake.Comments()) != 1 {
		t.Errorf("task %s, %d comments", got.State, len(r.fake.Comments()))
	}
	if n := r.notes(id, domain.PhaseCheckFailed); n != 1 {
		t.Errorf("%d notes of the failed check, want 1", n)
	}
	if n := r.fake.Count(http.MethodPost, "/repos/example-org/shop-web/check-runs"); n != 0 {
		t.Errorf("%d check runs made", n)
	}
}

func TestATaskAPersonRunsOnAPullRequestGetsNoCheck(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	r.do(req{method: http.MethodPost, path: "/api/task-specs/PR%20evidence/run", person: "Ken", json: true, body: `{"input":"` + prLink + `"}`}).has(t, http.StatusOK)
	if runs := r.fake.CheckRuns(); len(runs) != 0 {
		t.Errorf("check runs for a Run: %+v", runs)
	}
}
