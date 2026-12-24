package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	checkSpec = "name: regression-check\non:\n  workflow_dispatch: {}\npermissions:\n  tasks: [project-map]\nprompt: Check the change.\n"
	mapSpec   = "name: project-map\non:\n  workflow_dispatch: {}\npermissions:\n  forge:\n    \".\": [read, push]\nprompt: Map the repository.\n"
)

// startApp is a portal with the saved tasks regression-check, which lists project-map, and project-map, and task 71, a
// run of regression-check.
func startApp(t *testing.T) *app {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" }).withRepos()
	for file, text := range map[string]string{"tasks/regression-check.yaml": checkSpec, "tasks/project-map.yaml": mapSpec} {
		if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Text: text, By: "Ken"}); err != nil {
			t.Fatal(err)
		}
	}
	run := fromSpec(seeded("71", 5, domain.Running, ""), "regression-check")
	run.SpecVersion = 1
	a.seed(run)
	return a
}

func (a *app) startTool(id, name, input string) (string, bool) {
	a.t.Helper()
	args, _ := json.Marshal(map[string]string{"name": name, "input": input})
	r := toolCall(id, a.taskToken(id), "task_start")
	r.body = strings.Replace(r.body, `"arguments":{}`, `"arguments":`+string(args), 1)
	return toolText(a.t, a.do(r))
}

func (a *app) notesOf(id string) []string {
	a.t.Helper()
	rows, err := a.store().EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		a.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil && n.Text != "seeded" {
			out = append(out, n.Text)
		}
	}
	return out
}

func TestATaskStartsTheSavedTaskItListsAndTheStartedTaskKnowsWhoStartedIt(t *testing.T) {
	t.Parallel()
	a := startApp(t)
	text, isErr := a.startTool("71", "project-map", "the cart has no map")
	if isErr || !strings.HasPrefix(text, "started task ") || !strings.Contains(text, "on example-org/shop-web: https://portal.example.com/tasks/") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(text[:strings.Index(text, " on ")], "started task "), "")
	child := a.loadTask(id)
	parent, byTask := child.StartedByTask()
	switch {
	case !byTask || parent != "71" || child.Event.Source != domain.TaskSource || child.Spec.Name != "project-map":
		t.Errorf("child %s of %q from %v, want a project-map task of source task started by 71", child.ID, parent, child.Spec)
	case !strings.HasSuffix(child.Prompt, "\n\nthe cart has no map") || !strings.HasPrefix(child.Prompt, "Map the repository."):
		t.Errorf("prompt %q, want the saved task's prompt then the input", child.Prompt)
	case len(child.Repos) != 1 || len(child.Repos[0].Actions) != 2:
		t.Errorf("grants %+v, want the saved task's own: read and push", child.Repos)
	}
	if notes := a.notesOf("71"); len(notes) != 1 || notes[0] != "started task: #"+id+" project-map" {
		t.Errorf("notes of task 71 %q", notes)
	}
}

func TestATaskThatListsNoSuchTaskIsRefusedAndTheRefusalIsNotedOnIt(t *testing.T) {
	t.Parallel()
	a := startApp(t)
	text, isErr := a.startTool("71", "regression-check", "again")
	if !isErr || !strings.Contains(text, "does not list") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if notes := a.notesOf("71"); len(notes) != 1 || !strings.HasPrefix(notes[0], "task start refused: ") {
		t.Errorf("notes of task 71 %q", notes)
	}
	if got, err := a.store().StartedBy(context.Background(), "71"); err != nil || len(got) != 0 {
		t.Errorf("tasks started by 71 = %v, %v, want none", got, err)
	}
}

func TestTheSameStartWhileItRunsReturnsTheRunningTaskAndTheStartedTaskStartsNothing(t *testing.T) {
	t.Parallel()
	a := startApp(t)
	first, _ := a.startTool("71", "project-map", "need A")
	again, isErr := a.startTool("71", "project-map", "need A")
	if isErr || !strings.HasSuffix(again, "nothing started\n") || !strings.Contains(again, strings.TrimPrefix(strings.Split(first, " on ")[0], "started task ")) {
		t.Fatalf("error %v, again %q after %q", isErr, again, first)
	}
	got, err := a.store().StartedBy(context.Background(), "71")
	if err != nil || len(got) != 1 {
		t.Fatalf("started by 71 = %v, %v, want one", got, err)
	}
	child := got[0]
	a.play(string(child.ID), stateRow(t0, "", "queued", "started by event"), stateRow(t0, "queued", "starting", "slot"), stateRow(t0, "starting", "running", "up"))
	text, isErr := a.startTool(string(child.ID), "project-map", "x")
	if !isErr || !strings.Contains(text, "started by a task") {
		t.Errorf("a started task's start: error %v, text %q, want a refusal", isErr, text)
	}
}

func TestAProposalThatListsATaskNoSavedTaskHasIsRefusedAndOneThatListsASavedTaskIsKept(t *testing.T) {
	t.Parallel()
	a := startApp(t)
	setLevel(a, "Mia", domain.SpecScope("regression-check"), "all")
	text, isErr := a.propose("71", map[string]any{"why": "Map more", "target": "task_spec", "edits": []map[string]any{{"key": "permissions.tasks", "value": "[ghost]"}}})
	if !isErr || !strings.Contains(text, "no saved task is named \"ghost\"") {
		t.Fatalf("error %v, text %q, want the unknown name refused", isErr, text)
	}
	text, isErr = a.propose("71", map[string]any{"why": "Map more", "target": "task_spec", "edits": []map[string]any{{"key": "permissions.tasks", "value": "[project-map, regression-check]"}}})
	if isErr {
		t.Errorf("a proposal that lists saved tasks was refused: %q", text)
	}
}
