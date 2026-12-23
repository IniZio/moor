package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const armGitHubRules = "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"

// armStartRig is a Try of a draft of the dependency check that lists project-map, a saved task that pushes, over a saved
// version that lists nothing. Both arms' tasks are running. It gives the Try's two tasks.
func armStartRig(t *testing.T) (*tryRig, map[string]domain.Task) {
	t.Helper()
	r := newTryRigWith(t, armGitHubRules)
	if _, err := r.app.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/project-map.yaml", Text: mapSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	draft := strings.Replace(dependencySpec, depGrant, depGrant+"  tasks: [project-map]\n", 1)
	body, _ := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": draft, "base_version": 1})
	r.as(homeWriter).call(specTry("/api/tries", string(body))).has(t, http.StatusCreated)
	arms := r.byArm("1")
	for _, tk := range arms {
		r.app.play(string(tk.ID), stateRow(t0, "queued", "starting", "slot"), stateRow(t0, "starting", "running", "up"))
	}
	return r, arms
}

func TestAnArmThatRunsADraftStartsWhatTheDraftListsAndTheBaseArmIsRefusedIt(t *testing.T) {
	t.Parallel()
	r, arms := armStartRig(t)
	cand, base := arms["cand"], arms["base"]
	text, isErr := r.app.startTool(string(base.ID), "project-map", "the cart has no map")
	if !isErr || !strings.Contains(text, "lists no task") {
		t.Errorf("the base arm: error %v, text %q, want the refusal for a task its saved task does not list", isErr, text)
	}
	text, isErr = r.app.startTool(string(cand.ID), "project-map", "the cart has no map")
	if isErr || !strings.HasPrefix(text, "started task ") {
		t.Fatalf("the candidate arm: error %v, text %q, want a started task", isErr, text)
	}
	started, err := r.app.store().StartedBy(context.Background(), cand.ID)
	if err != nil || len(started) != 1 {
		t.Fatalf("started by the candidate = %v, %v, want one", started, err)
	}
	child := r.app.loadTask(string(started[0].ID))
	switch {
	case child.ArmRun != cand.ArmRun || !child.Measured() || child.HomeCommit != cand.HomeCommit:
		t.Errorf("child holds arm run %q home commit %q, want the candidate's %q and %q", child.ArmRun, child.HomeCommit, cand.ArmRun, cand.HomeCommit)
	case !strings.HasSuffix(string(child.Event.Group), "+try-"+string(cand.ArmRun)):
		t.Errorf("child group %q, want one that ends with the arm's id %s", child.Event.Group, cand.ArmRun)
	}
	if got, err := r.app.store().StartedBy(context.Background(), base.ID); err != nil || len(got) != 0 {
		t.Errorf("started by the baseline = %v, %v, want none", got, err)
	}
}

func TestATaskAnArmStartedAsksItsGitHubTokenAtReadLevelAndItsJSONShowsTheArmRun(t *testing.T) {
	t.Parallel()
	r, arms := armStartRig(t)
	cand := arms["cand"]
	if text, isErr := r.app.startTool(string(cand.ID), "project-map", "x"); isErr {
		t.Fatalf("start: %q", text)
	}
	started, err := r.app.store().StartedBy(context.Background(), cand.ID)
	if err != nil || len(started) != 1 {
		t.Fatalf("started by the candidate = %v, %v, want one", started, err)
	}
	id := string(started[0].ID)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	before := len(h.tokensFor("shop-web"))
	h.do(asProxy(http.MethodPost, "/internal/credentials/value", newTokens(h.key).mint(started[0].ID, domain.BoxProxy), `{"task":"`+id+`","credential":"github"}`)).has(t, http.StatusOK)
	got := h.tokensFor("shop-web")
	if len(got) == before {
		t.Fatal("no token request")
	}
	if want := map[string]string{"contents": "read", "pull_requests": "read"}; !reflect.DeepEqual(got[len(got)-1].Permissions, want) {
		t.Errorf("the started task asked %v, want %v although project-map grants push", got[len(got)-1].Permissions, want)
	}
	r.as(homeWriter).call(get("", "/api/tasks/"+id)).has(t, http.StatusOK, `"arm_run":"`+string(cand.ArmRun)+`"`)
}
