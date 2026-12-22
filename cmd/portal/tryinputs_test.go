package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// depInputs is the dependency check started by hand, with a choice that has a default and a required note.
var depInputs = strings.Replace(dependencySpec, `  schedule:
    - cron: "0 6 * * 1"`, `  workflow_dispatch:
    inputs:
      scope:
        description: What to check
        type: choice
        options: [majors, all]
        default: all
      note:
        description: Why it runs
        required: true`, 1)

var depInputsDraft = strings.Replace(depInputs, "prompt: Check the dependencies.", "prompt: Check the ${{ inputs.scope }} dependencies, first. ${{ inputs.note }}", 1)

func (r *tryRig) saveDepInputs() {
	r.t.Helper()
	r.saveDependencyCheck(strings.Replace(depInputs, "prompt: Check the dependencies.", "prompt: Check the ${{ inputs.scope }} dependencies. ${{ inputs.note }}", 1))
}

func draftTryWith(inputs map[string]string) req {
	b, _ := json.Marshal(map[string]any{"text": depInputsDraft, "input": "example-org/shop-web", "inputs": inputs})
	return specTry(depTryPath, string(b))
}

func TestATryOfASavedTaskWithInputsPassesTheSameInputsToBothArmsAndTheirPagesListThem(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	mia := r.as(homeWriter)
	mia.call(draftTryWith(map[string]string{"scope": "majors", "note": "before the freeze"})).has(t, http.StatusCreated, `"url":"/tries/1"`)
	arms := r.byArm("1")
	for arm, tk := range arms {
		if got := domain.EventInputs(tk.Event.Context); got["scope"] != "majors" || got["note"] != "before the freeze" || len(got) != 2 {
			t.Errorf("the %s arm's event holds inputs %v, want the two the Try was given", arm, got)
		}
	}
	if got := arms["cand"].Prompt; got != "Check the majors dependencies, first. before the freeze" {
		t.Errorf("the candidate's prompt %q", got)
	}
	if got := arms["base"].Prompt; got != "Check the majors dependencies. before the freeze" {
		t.Errorf("the baseline's prompt %q", got)
	}
	mia.call(get("", "/tasks/"+string(arms["cand"].ID))).has(t, http.StatusOK, "Inputs:", "scope: majors", "note: before the freeze")
}

func TestATryOfASavedTaskWithARequiredInputAndNoneGivenIsRefusedWithTheWordsARunUsesAndStartsNothing(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	mia := r.as(homeWriter)
	mia.call(draftTryWith(nil)).has(t, http.StatusUnprocessableEntity, `input "note" is required`, "scope (choice of majors, all; default all)")
	mia.call(draftTryWith(map[string]string{"note": "x", "scope": "none"})).has(t, http.StatusUnprocessableEntity, `is not one of "majors", "all"`)
	mia.call(draftTryWith(map[string]string{"note": "x", "region": "eu"})).has(t, http.StatusUnprocessableEntity, `there is no input "region"`)
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v started by refused Tries, want none", ids)
	}
}

func TestATryFormRefusalComesBackBesideTheFieldWithTheValuesKept(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	res := r.as(homeWriter).call(req{
		method: http.MethodPost, path: depTryPath, headers: map[string]string{"HX-Request": "true"},
		form: url.Values{"text": {depInputsDraft}, "input": {"example-org/shop-web"}, "inputs.scope": {"majors"}, "inputs.note": {""}},
	})
	res.has(t, http.StatusUnprocessableEntity, `id="tryfields"`, `hx-swap-oob="true"`, `<option value="majors" selected`)
	inOrder(t, res.body, `name="inputs.note"`, `input &#34;note&#34; is required.`)
}

func TestATryFormFromThePageHasTheSameFieldsAsRunThroughTheSameComponent(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	page := r.as(homeWriter).call(get("", "/task-specs/"+depSlug))
	page.has(t, http.StatusOK, `id="tryfields"`, `id="runfields"`, `name="inputs.scope"`, "What to check", "Why it runs")
	if n := strings.Count(page.body, `name="inputs.note"`); n != 2 {
		t.Errorf("the page has %d fields for note, want one in Run and one in Try", n)
	}
	if !strings.Contains(page.body, `hx-include="#tryinput, #tryfields"`) {
		t.Errorf("the Try does not post its fields: %s", page.body)
	}
}

func TestAKeyThatStartedATryWithSomeInputsRefusesOtherInputsAndGivesTheSameTryForTheSame(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 2, "text": depInputsDraft})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":3`)
	startWith := func(note string) map[string]any {
		return withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 3, "base_version": 2, "inputs": map[string]string{"note": note}}, "freeze")
	}
	args := startWith("before the freeze")

	first, isErr := r.tryStart(mia.session(), args)
	if isErr || !strings.HasPrefix(first, "try 1 started") {
		t.Fatalf("try_start with a key: error %v, %q", isErr, first)
	}
	ids := r.ids()
	if again, isErr := r.tryStart(mia.session(), args); isErr || again != first {
		t.Errorf("the same start again: error %v, %q, want the first answer %q", isErr, again, first)
	}
	other := startWith("after the freeze")
	want := "key: this key already started Try #1 with different values. Use a new key to start another\n"
	if text, isErr := r.tryStart(mia.session(), other); !isErr || text != want {
		t.Errorf("the key with other inputs: error %v, %q, want %q", isErr, text, want)
	}
	if got := r.ids(); len(got) != len(ids) {
		t.Errorf("tasks %v after the same key twice, want the first Try's %v", got, ids)
	}
}

func TestAPersonsAgentStartsATryWithInputsByNameAndIsRefusedForAMissingOne(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.saveDepInputs()
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 2, "text": depInputsDraft})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":3`)
	args := map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 3, "base_version": 2}

	text, isErr := r.tryStart(mia.session(), args)
	if !isErr || !strings.Contains(text, `input "note" is required`) {
		t.Fatalf("try_start with no inputs: error %v, %q, want the refusal a Run gives", isErr, text)
	}
	args["inputs"] = map[string]string{"note": "from my agent"}
	if text, isErr = r.tryStart(mia.session(), args); isErr || !strings.HasPrefix(text, "try 1 started") {
		t.Fatalf("try_start with inputs: error %v, %q", isErr, text)
	}
	for arm, tk := range r.byArm("1") {
		if got := domain.EventInputs(tk.Event.Context); got["note"] != "from my agent" {
			t.Errorf("the %s arm's event holds inputs %v", arm, got)
		}
	}
}
