package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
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
	if want := map[string]string{"contents": "read", "pull_requests": "read", "checks": "read"}; !reflect.DeepEqual(got[len(got)-1].Permissions, want) {
		t.Errorf("the started task asked %v, want %v although project-map grants push", got[len(got)-1].Permissions, want)
	}
	r.as(homeWriter).call(get("", "/api/tasks/"+id)).has(t, http.StatusOK, `"arm_run":"`+string(cand.ArmRun)+`"`)
}

func pinOf(t domain.Task, repo domain.Repo) (domain.Commit, bool) {
	for _, r := range t.Repos {
		if r.Repo == repo {
			return r.Commit, true
		}
	}
	return "", false
}

// libWriter is the starter who pushes to the repositories the draft reads, so a Try may grant them.
var libWriter = githubtest.User{ID: homeWriter.ID, Login: homeWriter.Login, Name: homeWriter.Name, Repositories: append([]string{"example-org/shop-lib", "example-org/shop-docs"}, homeWriter.Repositories...)}

var shopDocs = domain.Repo{Host: "github.com", Path: "example-org/shop-docs"}

const docsAtCreation = "e5c0ffee0005e5c0ffee0005e5c0ffee0005e5c0"

// mapOwnGrant is the grant of project-map's own repository, which docs-map adds a read of shop-lib and shop-docs to.
const mapOwnGrant = "    \".\": [read, push]\n"

// armPinRig is a Try of a draft that reads shop-lib and lists docs-map, which names shop-lib and shop-docs, and project-map,
// which names neither. Its candidate is running, pinned to the commits the repositories had when the Try was created.
func armPinRig(t *testing.T) (*tryRig, domain.Task) {
	t.Helper()
	r := newTryRigWith(t, armGitHubRules)
	ctx := context.Background()
	r.gh.AddInstallation("example-org", false, "example-org/shop-web", "example-org/shop-lib", "example-org/shop-docs")
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: webAtCreation})
	r.gh.SetTree("example-org/shop-lib", githubtest.Tree{Commit: libAtCreation})
	r.gh.SetTree("example-org/shop-docs", githubtest.Tree{Commit: docsAtCreation})
	r.portal.repos.Refresh(ctx)
	docsMap := strings.NewReplacer("name: project-map", "name: docs-map", mapOwnGrant, mapOwnGrant+"    \"example-org/shop-lib\": [read]\n    \"example-org/shop-docs\": [read]\n").Replace(mapSpec)
	for file, text := range map[string]string{"tasks/project-map.yaml": mapSpec, "tasks/docs-map.yaml": docsMap} {
		if _, err := r.app.store().SaveTaskSpec(ctx, domain.TaskSpecWrite{File: file, Text: text, By: "Ken"}); err != nil {
			t.Fatal(err)
		}
	}
	draft := strings.Replace(dependencySpec, depGrant, depGrant+"    \"example-org/shop-lib\": [read]\n  tasks: [project-map, docs-map]\n", 1)
	body, _ := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": draft, "base_version": 1})
	r.as(libWriter).call(specTry("/api/tries", string(body))).has(t, http.StatusCreated)
	cand := r.byArm("1")["cand"]
	r.app.play(string(cand.ID), stateRow(t0, "queued", "starting", "slot"), stateRow(t0, "starting", "running", "up"))
	if pin, ok := pinOf(cand, shopLib); !ok || pin != libAtCreation {
		t.Fatalf("the candidate pins shop-lib at %q (named %v), want %s", pin, ok, libAtCreation)
	}
	return r, cand
}

// namedPins shows the repositories of t other than its own, each with the commit t reads it at.
func namedPins(t domain.Task) string {
	var shown []string
	for _, r := range []domain.Repo{shopLib, shopDocs} {
		if pin, named := pinOf(t, r); named {
			shown = append(shown, fmt.Sprintf("%s@%q", r.Path, pin))
		}
	}
	return strings.Join(shown, " ")
}

// A task that an arm starts holds its caller's pin of each repository both name, and no pin for a repository only one of
// them names.
func TestATaskAnArmStartsHoldsTheCallersPinOfEachRepositoryBothNameAndNoOtherPin(t *testing.T) {
	t.Parallel()
	r, cand := armPinRig(t)
	for _, name := range []string{"docs-map", "project-map"} {
		if text, isErr := r.app.startTool(string(cand.ID), name, "x"); isErr || !strings.HasPrefix(text, "started task ") {
			t.Fatalf("start %s: error %v, text %q", name, isErr, text)
		}
	}
	started, err := r.app.store().StartedBy(context.Background(), cand.ID)
	if err != nil || len(started) != 2 {
		t.Fatalf("started by the candidate = %v, %v, want two", started, err)
	}
	want := map[domain.SpecName]string{
		"docs-map":    fmt.Sprintf("example-org/shop-lib@%q example-org/shop-docs@\"\"", libAtCreation),
		"project-map": "",
	}
	for _, s := range started {
		child := r.app.loadTask(string(s.ID))
		if got := namedPins(child); got != want[child.Spec.Name] {
			t.Errorf("%s holds %q, want %q: the candidate's pin of the repository both name, none for one only it names, and none for one only %s names", child.Spec.Name, got, want[child.Spec.Name], child.Spec.Name)
		}
	}
}
