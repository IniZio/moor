package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const agreeHead = "| Result | Case | What happened |\n|---|---|---|\n"

// endedWith runs the task, publishes line and summary as its result and ends its harness.
func (r *hookRig) endedWith(id, line, summary string) {
	r.t.Helper()
	r.running(id)
	in := task.PublishInput{Line: line, Summary: summary, EntryURL: "https://results.example/pages/" + id, Digest: "d-" + id}
	if _, err := r.portal.answers.Publish(context.Background(), domain.TaskID(id), in); err != nil {
		r.t.Fatal(err)
	}
	svc, _ := r.tasks()
	if _, err := svc.Report(context.Background(), domain.TaskID(id), task.Report{Kind: task.HarnessExited, Run: 1}); err != nil {
		r.t.Fatal(err)
	}
}

func startThreeRuns(t *testing.T, r *tryRig) map[string][]string {
	t.Helper()
	if _, err := r.git.Commit("tighter-prompt", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill}); err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"tighter-prompt","runs":3}`}).has(t, http.StatusCreated)
	var got struct{ Rows []struct{ Arm, Task string } }
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	byArm := map[string][]string{}
	for _, row := range got.Rows {
		byArm[row.Arm] = append(byArm[row.Arm], row.Task)
	}
	if len(byArm["cand"]) != 3 || len(byArm["base"]) != 3 {
		t.Fatalf("tasks per arm %v, want three each", byArm)
	}
	return byArm
}

// A Try's page and JSON say per input and arm how many case ids got one result word in every run, and list only the
// ids that differed or were not in every run.
func TestATryPageShowsWhichCasesGaveTheSameResultInEveryRun(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	byArm := startThreeRuns(t, r)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	table := func(rows ...string) string { return agreeHead + strings.Join(rows, "\n") + "\n" }
	cand := byArm["cand"]
	h.endedWith(cand[0], "Fail: b", table("| passed | `a` | ok |", "| failed | `b` | x |", "| passed | `c` | ok |", "| new | `n` | drafted |", "| failed | `launch-1` | x |"))
	h.endedWith(cand[1], "Fail: b", table("| passed | `a` | ok |", "| passed | `b` | ok |", "| passed | `c` | ok |"))
	h.endedWith(cand[2], "Fail: b", table("| passed | `a` | ok |", "| failed | `b` | x |"))
	for _, id := range byArm["base"] {
		h.endedWith(id, "Pass", "")
	}
	mia := r.as(homeWriter)

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "1 of 2 cases agree in 3 runs · same cases selected: no",
		`href="/tasks/`+cand[0]+`">failed</a>`, `href="/tasks/`+cand[1]+`">passed</a>`, `href="/tasks/`+cand[2]+`">failed</a>`)
	page.has(t, http.StatusOK, ">b<", ">c<")
	page.lacks(t, "launch-1", ">n<", ">a<")
	if n := strings.Count(page.body, "cases agree in"); n != 1 {
		t.Errorf("%d totals lines, want one: the baseline runs hold no results table", n)
	}
	var got struct {
		Agreement []domain.TryAgreement
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Agreement) != 1 || got.Agreement[0].Arm != "cand" || got.Agreement[0].Agree != 1 || got.Agreement[0].Cases != 2 || got.Agreement[0].SameCases ||
		len(got.Agreement[0].Differ) != 2 || got.Agreement[0].Differ[0].Case != "b" || got.Agreement[0].Differ[1].Words[2] != "" {
		t.Errorf("the compare JSON %+v", got.Agreement)
	}
}

// A run that published no case rows is named and left out: the ids the other runs agree on stay off the page.
func TestATryPageSaysWhichRunReportedNoCasesAndListsOnlyIdsThatDiffer(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	byArm := startThreeRuns(t, r)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	table := func(rows ...string) string { return agreeHead + strings.Join(rows, "\n") + "\n" }
	cand := byArm["cand"]
	h.endedWith(cand[0], "Pass", table("| passed | `a` | ok |", "| failed | `b` | x |"))
	h.endedWith(cand[1], "Pass", table("| passed | `a` | ok |", "| failed | `b` | x |"))
	h.endedWith(cand[2], "Box failed to start", "No cases ran.")
	for _, id := range byArm["base"] {
		h.endedWith(id, "Pass", "")
	}
	mia := r.as(homeWriter)

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "2 of 2 cases agree in 2 runs · 1 run reported no cases · same cases selected: yes", `href="/tasks/`+cand[2]+`"`)
	page.lacks(t, "0 of 0", ">a<", ">b<")
	var got struct {
		Agreement []domain.TryAgreement
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Agreement) != 1 || len(got.Agreement[0].Runs) != 2 || len(got.Agreement[0].Silent) != 1 || string(got.Agreement[0].Silent[0]) != cand[2] {
		t.Errorf("the compare JSON %+v", got.Agreement)
	}
}

// A Try whose runs publish no results table shows no agreement report, on the page or in its JSON.
func TestATryWithoutResultsTablesShowsNoAgreement(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	byArm := startThreeRuns(t, r)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	for _, id := range append(byArm["cand"], byArm["base"]...) {
		h.endedWith(id, "Pass: fine", "A summary with no table.")
	}
	mia := r.as(homeWriter)
	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Try #1")
	page.lacks(t, "cases agree", `id="agreement"`)
	if body := mia.call(get("", "/api/tries/1")).body; strings.Contains(body, "agreement") {
		t.Errorf("the compare JSON names an agreement: %s", body)
	}
}
