package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	releaseSpec = "name: release-check\non:\n  workflow_dispatch: {}\npermissions:\n  tasks: [deploy]\nprompt: Check the release.\n"
	deploySpec  = `name: deploy
on:
  workflow_dispatch:
    inputs:
      env:
        type: choice
        options: [staging, production]
        default: staging
      note:
        description: A line for the deploy
prompt: Deploy to ${{ inputs.env }}.${{ inputs.note }}
`
	scheduledDeploySpec = `name: nightly deploy
repositories:
  - example-org/shop-web
on:
  schedule:
    - cron: "0 6 * * 1"
  workflow_dispatch:
    inputs:
      env:
        type: choice
        options: [staging, production]
        default: staging
prompt: Deploy ${{ event.repository.full_name }} to ${{ inputs.env }}.
`
)

// inputsApp is a portal with release-check, which lists deploy, deploy, whose inputs are env and note, and task 71, a run
// of release-check.
func inputsApp(t *testing.T) *app {
	t.Helper()
	a := newApp(t).withRepos()
	for file, text := range map[string]string{"tasks/release-check.yaml": releaseSpec, "tasks/deploy.yaml": deploySpec} {
		if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Text: text, By: "Ken"}); err != nil {
			t.Fatal(err)
		}
	}
	run := fromSpec(seeded("71", 5, domain.Running, ""), "release-check")
	run.SpecVersion = 1
	a.seed(run)
	return a
}

func (a *app) startWithInputs(id string, args map[string]any) (string, bool) {
	a.t.Helper()
	raw, _ := json.Marshal(args)
	r := toolCall(id, a.taskToken(id), "task_start")
	r.body = strings.Replace(r.body, `"arguments":{}`, `"arguments":`+string(raw), 1)
	return toolText(a.t, a.do(r))
}

func (a *app) runDeploy(body string) reply {
	a.t.Helper()
	return a.do(req{method: http.MethodPost, path: "/api/task-specs/deploy/run", person: "Ken", json: true, body: body})
}

// startedID is the task a start answered with, once it answered OK.
func startedID(t *testing.T, res reply) string {
	t.Helper()
	res.has(t, http.StatusOK)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(res.body), &out); err != nil || out.Task.ID == "" {
		t.Fatalf("no task in %q: %v", res.body, err)
	}
	return out.Task.ID
}

func TestATaskStartsASavedTaskWithInputsByNameAndTheStartedTaskShowsThem(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	text, isErr := a.startWithInputs("71", map[string]any{"name": "deploy", "input": "after the freeze", "inputs": map[string]string{"env": "production", "note": " Quietly."}})
	if isErr || !strings.HasPrefix(text, "started task ") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	id := strings.TrimPrefix(text[:strings.Index(text, " on ")], "started task ")
	child := a.loadTask(id)
	if child.Prompt != "Deploy to production. Quietly.\n\nafter the freeze" {
		t.Errorf("prompt %q, want the inputs filled in and the text after it", child.Prompt)
	}
	a.do(get("Ken", "/tasks/"+id)).has(t, http.StatusOK, "Input from release-check #71", "after the freeze", "Inputs from release-check #71", "env: production", "note:  Quietly.")
	again, _ := a.startWithInputs("71", map[string]any{"name": "deploy", "input": "after the freeze", "inputs": map[string]string{"env": "staging"}})
	if strings.Contains(again, "running already") {
		t.Errorf("a start with other inputs answered with the running task: %q", again)
	}
}

func TestATaskStartWithAnInputTheSavedTaskDoesNotAllowIsRefusedNamingItsInputs(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	text, isErr := a.startWithInputs("71", map[string]any{"name": "deploy", "inputs": map[string]string{"env": "qa"}})
	if !isErr || !strings.Contains(text, `input "env": "qa" is not one of "staging", "production"`) || !strings.Contains(text, "env (choice of staging, production; default staging), note (string)") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if got, err := a.store().StartedBy(context.Background(), "71"); err != nil || len(got) != 0 {
		t.Errorf("tasks started by 71 = %v, %v, want none", got, err)
	}
}

func TestARunByHandFillsTheInputsItGivesByNameAndTheDefaultsOfTheRest(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	given := startedID(t, a.runDeploy(`{"input":"example-org/shop-web","inputs":{"env":"production"}}`))
	plain := startedID(t, a.runDeploy(`{"input":"example-org/shop-web"}`))
	if got := a.loadTask(given).Prompt; got != "Deploy to production." {
		t.Errorf("prompt with inputs %q", got)
	}
	if got := a.loadTask(plain).Prompt; got != "Deploy to staging." {
		t.Errorf("prompt with no inputs %q, want the default", got)
	}
	a.runDeploy(`{"input":"example-org/shop-web","inputs":{"region":"eu"}}`).has(t, http.StatusUnprocessableEntity, `there is no input \"region\"`, "env (choice of staging, production; default staging)")
}

func TestARerunOfARunStartedWithInputsStartsWithTheSameInputs(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	first := startedID(t, a.runDeploy(`{"input":"example-org/shop-web","inputs":{"env":"production","note":" Again."}}`))
	a.play(first, stateRow(t0, "queued", "done", "published"))
	again := startedID(t, a.do(req{method: http.MethodPost, path: "/api/tasks/" + first + "/retry", person: "Ken", json: true, body: "{}"}))
	if got := a.loadTask(again).Prompt; got != "Deploy to production. Again." {
		t.Errorf("re-run prompt %q, want the inputs of the first run", got)
	}
}

func TestAScheduleStartsASavedTaskWithTheDefaultsOfItsInputs(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/nightly-deploy.yaml": scheduledDeploySpec})
	r.tick(monday)
	ids := r.taskIDs()
	if len(ids) != 1 {
		t.Fatalf("tasks %v, want one", ids)
	}
	if got := r.load(ids[0]).Prompt; got != "Deploy example-org/shop-web to staging." {
		t.Errorf("prompt %q, want the default of env", got)
	}
}
