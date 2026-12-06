package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestATryRunsEachCaseOnBothArmsAndItsPageComparesThem(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	cand, err := r.git.Commit("tighter-prompt", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	body := `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"tighter-prompt"}`
	started := mia.call(req{method: http.MethodPost, path: "/api/tries", body: body, json: true})
	started.has(t, http.StatusCreated, `"url":"/tries/1"`)
	ids := r.ids()
	if len(ids) != 2 {
		t.Fatalf("tasks %v, want one per arm", ids)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	_, db := r.app.tasks()
	byArm := armsOf(h, ids, domain.Commit(cand))
	if len(byArm) != 2 || !strings.Contains(r.skillOf(byArm["cand"].ID, "majors-first"), "majors first") || r.skillOf(byArm["base"].ID, "majors-first") != "" {
		t.Fatalf("the arms ran %+v, want one at the branch and one at main", byArm)
	}
	h.ended(string(byArm["cand"].ID), "Pass: two majors bumped")
	h.ended(string(byArm["base"].ID), "Fail: the lock file did not parse")
	if err := db.KeepUsage(context.Background(), byArm["cand"].ID, domain.Usage{Steps: 41, Tokens: 180_000, Model: "model-a"}); err != nil {
		t.Fatal(err)
	}
	if err := db.KeepUsage(context.Background(), byArm["base"].ID, domain.Usage{Steps: 57, Tokens: 240_000, Model: "model-a"}); err != nil {
		t.Fatal(err)
	}

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Try #1", "home tighter-prompt against the newest home", "pass +1/1, tokens -25%", "180k", "240k",
		`<a class="lnk" href="/tasks/`+string(byArm["base"].ID)+`/agent">Transcript</a>`)
	page.lacks(t, "/tasks/"+string(byArm["cand"].ID)+"/agent")
	var got struct {
		Delta string
		Rows  []struct {
			Case, Arm, Verdict string
			Steps              *int
			Minutes            *float64
		}
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 || got.Rows[0].Arm != "cand" || got.Rows[0].Verdict != "pass" || got.Rows[1].Verdict != "fail" ||
		got.Rows[0].Case != "example-org/shop-web" || *got.Rows[1].Steps != 57 || got.Rows[0].Minutes == nil {
		t.Errorf("the compare JSON %+v", got)
	}
	mia.call(req{method: http.MethodPost, path: "/api/tries", body: `{"spec":"Dependency check","cases":[],"home_ref":"x"}`, json: true}).has(t, http.StatusUnprocessableEntity, "The Try cannot start: give 1 to 20 cases.")
	mia.call(req{method: http.MethodPost, path: "/api/tries", body: `{"spec":"Nope","cases":["example-org/shop-web"],"home_ref":"tighter-prompt"}`, json: true}).has(t, http.StatusNotFound)
}

// majorsFile is a team skill that says to check the majors first.
const majorsFile, majorsSkill = "skills/majors-first/SKILL.md", "---\nname: majors-first\ndescription: Check the majors first.\n---\nCheck the dependencies, majors first.\n"

// skillOf is the SKILL.md of the skill name the task's desk gets, and empty when it gets no skill of that name.
func (r *tryRig) skillOf(id domain.TaskID, name string) string {
	r.t.Helper()
	got := r.app.do(skillsReq(string(id), r.app.taskToken(string(id))))
	if got.code == http.StatusNoContent {
		return ""
	}
	got.has(r.t, http.StatusOK)
	return unpack(r.t, got.body)[name+"/SKILL.md"]
}

// saveDependencyCheck saves text as v2 of the dependency check over the imported v1.
func (r *tryRig) saveDependencyCheck(text string) {
	r.t.Helper()
	b, _ := json.Marshal(map[string]any{"base": 1, "text": text})
	r.as(homeWriter).call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(r.t, http.StatusOK, `"version":2`)
}

// armsOf maps each task to its arm by the home commit it ran at.
func armsOf(h *hookRig, ids []string, cand domain.Commit) map[string]domain.Task {
	byArm := map[string]domain.Task{}
	for _, id := range ids {
		tk := h.load(id)
		arm := "base"
		if tk.HomeCommit == cand {
			arm = "cand"
		}
		byArm[arm] = tk
	}
	return byArm
}

// ended runs the task, publishes line as its result and ends its harness.
func (r *hookRig) ended(id, line string) {
	r.t.Helper()
	r.running(id)
	if err := r.publish(id, "d-"+id, line); err != nil {
		r.t.Fatal(err)
	}
	svc, _ := r.tasks()
	if _, err := svc.Report(context.Background(), domain.TaskID(id), task.Report{Kind: task.HarnessExited, Run: 1}); err != nil {
		r.t.Fatal(err)
	}
}

// A Try measures, so its tasks run to their end even under a spec that cancels in progress: they supersede no
// task, an ordinary Run supersedes none of them, and the runs of one case leave each other alone.
func TestATryUnderCancelInProgressNeitherSupersedesNorIsSuperseded(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.saveDependencyCheck(strings.Replace(dependencySpec, "prompt:", "concurrency:\n  cancel-in-progress: true\nprompt:", 1))
	if _, err := r.git.Commit("cancelling", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill}); err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	run := func() string {
		before := r.ids()
		mia.call(req{
			method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", json: true,
			body: `{"input":"example-org/shop-web","home_ref":"cancelling"}`,
		}).has(t, http.StatusOK)
		return newIDs(before, r.ids())[0]
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	first := run()
	before := r.ids()
	mia.call(req{
		method: http.MethodPost, path: "/api/tries", json: true,
		body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"cancelling","base_ref":"cancelling","runs":2}`,
	}).has(t, http.StatusCreated)
	tried := newIDs(before, r.ids())
	if len(tried) != 4 {
		t.Fatalf("the Try started %v, want two runs of both arms", tried)
	}
	if s := h.load(first).State; !s.Live() {
		t.Errorf("the Try ended the Run started before it: %s", s)
	}
	run()
	if s := h.load(first).State; s != domain.Superseded {
		t.Errorf("a newer Run left the older one %s, want it superseded", s)
	}
	for _, id := range tried {
		h.ended(id, "Pass: no CVE open")
	}
	var got struct{ Rows []struct{ Verdict string } }
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	for _, row := range got.Rows {
		if row.Verdict != "pass" {
			t.Errorf("the compare rows %+v, want every run to pass", got.Rows)
			break
		}
	}
}

// A Try measures, so its tasks of a pull request spec post nothing on the pull request, neither a result nor a
// failure, while their results still fill the compare table.
func TestATryOfAPullRequestSpecPostsNothingOnThePullRequest(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	if _, err := r.git.Commit("pr-try", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec}); err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{
		method: http.MethodPost, path: "/api/tries", json: true,
		body: `{"spec":"PR evidence","cases":["` + prLink + `"],"home_ref":"pr-try"}`,
	}).has(t, http.StatusCreated)
	ids := r.ids()
	if len(ids) != 2 {
		t.Fatalf("tasks %v, want one per arm", ids)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	h.ended(ids[0], "Pass: five of five flows")
	h.fail(ids[1])
	if got := h.load(ids[0]).State; got != domain.Done {
		t.Errorf("the measured task with a result is %s, want done", got)
	}
	if c := r.gh.Comments(); len(c) != 0 {
		t.Errorf("a Try posted %+v", c)
	}
	var got struct{ Rows []struct{ Verdict string } }
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 {
		t.Errorf("the compare rows %+v, want one per arm", got.Rows)
	}
}

func newIDs(before, after []string) []string {
	var out []string
	for _, id := range after {
		if !slices.Contains(before, id) {
			out = append(out, id)
		}
	}
	return out
}
