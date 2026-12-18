package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func startOver(t *testing.T, r *reachRig, tok, body string) string {
	t.Helper()
	w := r.do(asService(http.MethodPost, "/api/tasks", tok, body))
	w.has(t, http.StatusCreated)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(w.body), &out); err != nil || out.Task.ID == "" {
		t.Fatalf("start: %v %s", err, w.body)
	}
	return out.Task.ID
}

func TestATaskStartedOverTheAPIRecordsItsHarness(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("compare")
	named := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go","harness":"cursor"}`)
	plain := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go again"}`)
	r.do(asService(http.MethodGet, "/api/tasks/"+named, tok, "")).has(t, http.StatusOK, `"harness":"cursor"`)
	r.do(asService(http.MethodGet, "/api/tasks/"+plain, tok, "")).has(t, http.StatusOK, `"harness":"claude"`)
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/legacy","prompt":"x","harness":"No Such"}`)).has(t, http.StatusUnprocessableEntity, "not an agent name")
}

func TestATaskStartedOverTheAPIHasTheForgeActionsItsStarterPicked(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("compare")
	none := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go","forge":[]}`)
	plain := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go"}`)
	reads := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go","forge":["read"]}`)
	opens := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go","forge":["push","pull_request"]}`)
	r.do(asService(http.MethodGet, "/api/tasks/"+none, tok, "")).has(t, http.StatusOK, `"repositories":[{"repository":"github.com/example-org/legacy","actions":[]}]`)
	r.do(asService(http.MethodGet, "/api/tasks/"+plain, tok, "")).has(t, http.StatusOK, `"repositories":[{"repository":"github.com/example-org/legacy","actions":["read"]}]`)
	r.do(asService(http.MethodGet, "/api/tasks/"+reads, tok, "")).has(t, http.StatusOK, `"repositories":[{"repository":"github.com/example-org/legacy","actions":["read"]}]`)
	r.do(asService(http.MethodGet, "/api/tasks/"+opens, tok, "")).has(t, http.StatusOK, `"repositories":[{"repository":"github.com/example-org/legacy","actions":["push","pull_request"]}]`)
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/legacy","prompt":"x","forge":["merge"]}`)).has(t, http.StatusUnprocessableEntity, "unknown GitHub access")
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/legacy","prompt":"x","forge":["pull_request"]}`)).has(t, http.StatusUnprocessableEntity, "needs push")
}
