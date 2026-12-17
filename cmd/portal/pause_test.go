package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func pauseReq(person, slug, verb string) req {
	return req{method: http.MethodPost, path: "/api/task-specs/" + slug + "/" + verb, person: person, json: true, body: "{}"}
}

func TestAPausedScheduleStartsNothingUntilResumedAndRunStillWorks(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/sweep.yaml": sweepSpec})
	r.do(pauseReq("Mia", "sweep", "pause")).has(t, http.StatusOK, `"paused":true`, `"by":"Mia"`)
	r.tick(monday)
	if ids := r.taskIDs(); len(ids) != 0 {
		t.Fatalf("a paused schedule started %v", ids)
	}
	r.runOn("CVE sweep", "example-org/shop-web").has(t, http.StatusOK)
	if ids := r.taskIDs(); len(ids) != 1 {
		t.Fatalf("Run by hand on a paused saved task started %v, want one", ids)
	}
	if body := r.do(get("Mia", "/api/task-specs/sweep/versions")).body; strings.Count(body, `"version"`) != 1 {
		t.Errorf("a pause made a version: %s", body)
	}
	r.do(pauseReq("Mia", "sweep", "resume")).has(t, http.StatusOK, `"paused":false`)
	r.tick(monday.Add(7 * 24 * time.Hour))
	if ids := r.taskIDs(); len(ids) != 2 {
		t.Fatalf("after resume the next Monday started %v, want two tasks in all", ids)
	}
}

func TestAPausedPullRequestTaskHearsNoDelivery(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.do(pauseReq("Mia", "code-review", "pause")).has(t, http.StatusOK)
	if got := r.hook("d-1", "opened", "5f0e2b19c4d7"); len(got.Tasks) != 1 || !strings.Contains(got.Outcome, "started 1 of 1") {
		t.Fatalf("with Code review paused: %+v", got)
	}
	r.do(pauseReq("Mia", "code-review", "resume")).has(t, http.StatusOK)
	if got := r.hook("d-2", "synchronize", "a1b2c3d4e5f6"); len(got.Tasks) != 2 {
		t.Fatalf("after resume: %+v", got)
	}
}

func TestPausingIsAFormPostThatFlipsThePageAndTheList(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/audit.yaml": auditSpec, "tasks/notes.yaml": "name: Notes\non:\n  workflow_dispatch:\nprompt: Write notes.\n"})
	active := r.do(get("Mia", "/saved/audit"))
	active.has(t, http.StatusOK, `action="/api/task-specs/audit/pause"`, "Pause</button>")
	active.has(t, http.StatusOK, "No runs yet. It starts on ")
	active.lacks(t, "Paused")
	r.do(get("Mia", "/saved/notes")).lacks(t, "/pause\"", "Pause</button>")
	res := r.do(req{method: http.MethodPost, path: "/api/task-specs/audit/pause", person: "Mia", form: url.Values{}})
	if res.code != http.StatusSeeOther {
		t.Fatalf("form post answered %d: %s", res.code, res.body)
	}
	page := r.do(get("Mia", "/saved/audit"))
	page.has(t, http.StatusOK, `action="/api/task-specs/audit/resume"`, "Resume</button>", `mo-sv-paused">Paused</span>`, "· Mia, ", "Paused by Mia, ", ". Starts only by hand until resumed.</p>", "No runs yet. Paused, so it starts only by hand.")
	page.lacks(t, "It starts on")
	r.do(get("Mia", "/task-specs")).has(t, http.StatusOK, `mo-sv-paused">Paused</span>`)
	r.do(pauseReq("Mia", "notes", "pause")).has(t, http.StatusUnprocessableEntity, "starts only by hand")
	r.do(pauseReq("Mia", "nothing-here", "pause")).has(t, http.StatusNotFound)
}
