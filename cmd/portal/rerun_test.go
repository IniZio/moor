package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// stateReasons lists the reason of every state row of a task, oldest first.
func (r *hookRig) stateReasons(id string) []string {
	r.t.Helper()
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, row := range rows {
		var d struct{ Reason string }
		if row.Kind == domain.KindState && json.Unmarshal(row.Data, &d) == nil {
			out = append(out, d.Reason)
		}
	}
	return out
}

// fail takes a task to failed the way a Box that did not start does.
func (r *hookRig) fail(id string) {
	r.t.Helper()
	svc, _ := r.tasks()
	ctx := context.Background()
	if _, err := svc.Report(ctx, domain.TaskID(id), task.Report{Kind: task.SlotTaken, Runner: "build-1"}); err != nil {
		r.t.Fatal(err)
	}
	if _, err := svc.Report(ctx, domain.TaskID(id), task.Report{Kind: task.PartFailed, Run: 1, Text: "the Box image was not found"}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *hookRig) runTask(spec, input string) string {
	r.t.Helper()
	res := r.runOn(spec, input)
	res.has(r.t, http.StatusOK)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		r.t.Fatal(err)
	}
	return out.Task.ID
}

func (r *hookRig) reRun(person, id string) reply {
	return r.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/retry", person: person, json: true, body: "{}"})
}

func TestARunRecordsThePersonWhileAWebhookStillSaysEvent(t *testing.T) {
	r := newHookRig(t, defaultHome())
	hooked := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	ran := r.runTask("PR evidence", prLink)
	if got := r.stateReasons(ran); len(got) == 0 || got[0] != "started by Ken with Run" {
		t.Errorf("a Run's first state row = %v", got)
	}
	if got := r.stateReasons(hooked); len(got) == 0 || got[0] != "started by event" {
		t.Errorf("a webhook's first state row = %v", got)
	}
	page := r.runPage(ran)
	if !strings.Contains(page, "Started by Ken") || strings.Contains(page, "Started by a github event") {
		t.Errorf("the Run page of a Run does not name the person alone")
	}
}

func TestReRunOfAFailedRunStartsAgainFromTheSameLinkAtTheCurrentHead(t *testing.T) {
	r := newHookRig(t, defaultHome())
	id := r.runTask("PR evidence", prLink)
	r.fail(id)
	hooked := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.fail(hooked)
	if !strings.Contains(r.runPage(id), "/api/tasks/"+id+"/retry") {
		t.Error("the failed Run offers no Re-run")
	}
	if strings.Contains(r.runPage(hooked), "/api/tasks/"+hooked+"/retry") {
		t.Error("the failed webhook task offers Re-run")
	}
	r.reRun("Ana", hooked).has(t, http.StatusConflict, "Only a failed task that a person started can be re-run.")

	r.fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: 90, Title: "Add search to the shop", Author: "ana", SHA: "9a8b7c6d5e4f", Branch: "search"})
	res := r.reRun("Ana", id)
	res.has(t, http.StatusOK)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		t.Fatal(err)
	}
	again := r.load(out.Task.ID)
	if string(again.ID) == id || again.StartedBy != "Ana" || again.Spec == nil || again.Spec.Name != "PR evidence" || again.Commit != "9a8b7c6d5e4f" ||
		!strings.Contains(again.Prompt, "9a8b7c6d5e4f") || strings.Contains(again.Prompt, "5f0e2b19c4d7") || again.State != domain.Waiting {
		t.Errorf("re-run task %+v", again)
	}
	if got := r.stateReasons(out.Task.ID); len(got) == 0 || got[0] != "started by Ana with Run" {
		t.Errorf("the re-run's first state row = %v", got)
	}
	r.do(hx(req{method: http.MethodPost, path: "/api/tasks/" + id + "/retry", person: "Ana"})).has(t, http.StatusOK, "on pull request #90.")
}

func TestReRunOfARunOnARepositoryStartsAgainOnTheSameRepository(t *testing.T) {
	r := newHookRig(t, map[string]string{"tasks/sweep.yaml": sweepSpec})
	id := r.runTask("CVE sweep", "example-org/shop-web")
	r.reRun("Ken", id).has(t, http.StatusConflict, "Only a failed task that a person started can be re-run.")
	r.fail(id)
	res := r.do(hx(req{method: http.MethodPost, path: "/api/tasks/" + id + "/retry", person: "Ken"}))
	res.has(t, http.StatusOK, "Started task #2 on example-org/shop-web.")
	again := r.load("2")
	if again.Repo != r.load(id).Repo || again.StartedBy != "Ken" || again.Spec == nil || again.Spec.Name != "CVE sweep" {
		t.Errorf("re-run task %+v", again)
	}
}
