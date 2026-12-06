package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// storedOnly is a portal whose home holds no tasks/ file, with each given spec saved in moor as version 1.
func storedOnly(t *testing.T, specs map[string]string) *hookRig {
	t.Helper()
	r := newHookRig(t, map[string]string{"README.md": "the team home\n"}, specsInMoor)
	for slug, text := range specs {
		body, err := json.Marshal(map[string]any{"base": 0, "text": text, "note": "saved in moor"})
		if err != nil {
			t.Fatal(err)
		}
		r.do(req{method: http.MethodPut, path: "/api/task-specs/" + slug, person: "Mia", json: true, body: string(body)}).has(t, http.StatusOK, `"version":1`)
	}
	return r
}

func TestAScheduleStartsATaskFromASpecSavedInMoorThatTheHomeLacks(t *testing.T) {
	t.Parallel()
	r := storedOnly(t, map[string]string{"audit": auditSpec})
	r.fake.SetDefaultBranch("example-org/shop-web", "trunk")
	r.tick(monday)
	r.tick(monday.Add(time.Minute))
	ids := r.taskIDs()
	if len(ids) != 1 {
		t.Fatalf("tasks %v, want one", ids)
	}
	got := r.load(ids[0])
	if got.Prompt != "Audit example-org/shop-web on trunk for 0 6 * * 1." || got.Spec == nil || got.Spec.File != "tasks/audit.yaml" || got.SpecVersion != 1 {
		t.Errorf("task %+v, want the audit prompt and tasks/audit.yaml v1", got)
	}
}

func TestAPullRequestWebhookStartsATaskFromASpecSavedInMoorThatTheHomeLacks(t *testing.T) {
	t.Parallel()
	r := storedOnly(t, map[string]string{"pr-evidence": evidenceSpec})
	got := r.hook("d-1", "opened", "5f0e2b19c4d7")
	if got.Duplicate || len(got.Tasks) != 1 || !strings.Contains(got.Outcome, "started 1 of 1") {
		t.Fatalf("reply %+v, want one task started", got)
	}
	tk := r.load(got.Tasks[0])
	if tk.Prompt != "Show evidence for https://github.com/example-org/shop-web/pull/90 at 5f0e2b19c4d7." || tk.SpecVersion != 1 || tk.Spec == nil || tk.Spec.File != prSpecFile {
		t.Errorf("task %+v, want the evidence prompt and %s v1", tk, prSpecFile)
	}
}

func TestARunByHandStartsATaskFromAnEditedSpecSavedInMoorThatTheHomeLacks(t *testing.T) {
	t.Parallel()
	r := storedOnly(t, map[string]string{"sweep": sweepSpec})
	edited, err := json.Marshal(map[string]any{"base": 1, "text": strings.Replace(sweepSpec, "Sweep", "Sweep again", 1)})
	if err != nil {
		t.Fatal(err)
	}
	r.do(req{method: http.MethodPut, path: "/api/task-specs/sweep", person: "Mia", json: true, body: string(edited)}).has(t, http.StatusOK, `"version":2`)
	r.runOn("CVE sweep", "example-org/shop-web").has(t, http.StatusOK)
	ids := r.taskIDs()
	if len(ids) != 1 {
		t.Fatalf("tasks %v, want one", ids)
	}
	if tk := r.load(ids[0]); tk.SpecVersion != 2 || !strings.HasPrefix(tk.Prompt, "Sweep again ") || tk.State != domain.Queued {
		t.Errorf("task %+v, want v2 of the sweep, queued", tk)
	}
}
