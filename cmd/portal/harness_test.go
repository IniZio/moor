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
	r := reachApp(t)
	tok := r.as(ana).mint("compare")
	named := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go","harness":"cursor"}`)
	plain := startOver(t, r, tok, `{"repository":"example-org/legacy","prompt":"go again"}`)
	r.do(asService(http.MethodGet, "/api/tasks/"+named, tok, "")).has(t, http.StatusOK, `"harness":"cursor"`)
	r.do(asService(http.MethodGet, "/api/tasks/"+plain, tok, "")).has(t, http.StatusOK, `"harness":"claude"`)
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/legacy","prompt":"x","harness":"No Such"}`)).has(t, http.StatusUnprocessableEntity, "not a harness name")
}
