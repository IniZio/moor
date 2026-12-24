package main

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// shipSpec declares one input of each type, in this order: a choice, a required string, a number and a boolean.
const shipSpec = `name: ship
on:
  workflow_dispatch:
    inputs:
      env:
        description: Where it goes
        type: choice
        options: [staging, production]
        default: staging
      note:
        description: A line for the changelog
        required: true
      shards:
        type: number
        default: "2"
      dry_run:
        description: Change nothing
        type: boolean
        default: "true"
prompt: Ship ${{ inputs.note }} to ${{ inputs.env }} on ${{ inputs.shards }} shards, dry run ${{ inputs.dry_run }}.
`

func shipApp(t *testing.T) *app {
	t.Helper()
	a := inputsApp(t)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/ship.yaml", Text: shipSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	return a
}

// runForm posts the fields the Run menu posts, as htmx sends them.
func (a *app) runForm(fields url.Values) reply {
	a.t.Helper()
	fields.Set("input", "example-org/shop-web")
	return a.do(req{method: http.MethodPost, path: "/api/task-specs/ship/run", person: "Ken", form: fields, headers: map[string]string{"HX-Request": "true"}})
}

var startedTaskID = regexp.MustCompile(`Started task #(\d+)`)

// startedTask is the number of the task a start answered with, once it answered OK.
func startedTask(t *testing.T, res reply) string {
	t.Helper()
	res.has(t, http.StatusOK)
	m := startedTaskID.FindStringSubmatch(res.body)
	if m == nil {
		t.Fatalf("no started task in %q", res.body)
	}
	return m[1]
}

// inOrder fails unless each part is in body, each after the one before it.
func inOrder(t *testing.T, body string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(body[at:], p)
		if i < 0 {
			t.Errorf("%q is not in the page after offset %d", p, at)
			return
		}
		at += i + len(p)
	}
}

func TestTheRunFormOfASavedTaskWithInputsHasOneFieldPerInputInDeclaredOrderUnderTheRepository(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	page := a.do(get("Ken", "/task-specs/ship"))
	page.has(t, http.StatusOK, `<div id="runfields"`, `name="inputs.env"`, `name="inputs.note"`, `name="inputs.shards"`, `name="inputs.dry_run"`,
		"Where it goes", "A line for the changelog", "Change nothing", `<option value="staging" selected`, `<option value="production">`, `value="2"`)
	inOrder(t, page.body, `<label for="runinput">`, `id="runfields"`, `>env</label>`, `>note</label>`, `>shards</label>`, `>dry_run</label>`, `name="harness"`)
	fields := page.body[strings.Index(page.body, `id="runfields"`):]
	fields = fields[:strings.Index(fields, `name="harness"`)]
	for name, want := range map[string]string{"note": " required", "env": "", "shards": ""} {
		i := strings.Index(fields, `name="inputs.`+name+`"`)
		tag := fields[strings.LastIndex(fields[:i], "<") : i+strings.Index(fields[i:], ">")]
		if strings.Contains(tag, " required") != (want != "") {
			t.Errorf("the field of %s is %q, required = %v, want %v", name, tag, strings.Contains(tag, " required"), want != "")
		}
	}
	if i := strings.Index(fields, `type="checkbox"`); i < 0 || !strings.Contains(fields[i:i+strings.Index(fields[i:], ">")], " checked") {
		t.Error("the boolean with default true is not a ticked checkbox")
	}
	for _, c := range []string{`type="checkbox"`, `value="false"`} {
		if !strings.Contains(fields, c) {
			t.Errorf("the fields lack %s", c)
		}
	}
	if !strings.Contains(page.body, `hx-params="input,harness,inputs.env,inputs.note,inputs.shards,inputs.dry_run"`) {
		t.Errorf("Start posts other fields than the repository, the agent and the inputs: %s", page.body)
	}
}

func TestTheRunFormOfASavedTaskWithNoInputsIsTheFormItWas(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	page := a.do(get("Ken", "/task-specs/release-check"))
	page.has(t, http.StatusOK, `<label for="runinput">`, `hx-params="input,harness"`, `name="harness"`)
	page.lacks(t, "runfields", "inputs.")
}

func TestARunFromTheFormStartsWithTheValuesItPostsAndTheTaskPageListsThem(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	res := a.runForm(url.Values{"inputs.env": {"production"}, "inputs.note": {"the cart"}, "inputs.shards": {""}, "inputs.dry_run": {"false"}})
	id := startedTask(t, res)
	if got := a.loadTask(id).Prompt; got != "Ship the cart to production on 2 shards, dry run false." {
		t.Errorf("prompt %q, want the posted values, the default for the blank number, and false for a box left unticked", got)
	}
	page := a.do(get("Ken", "/tasks/"+id))
	page.has(t, http.StatusOK, "Inputs:", "env: production", "note: the cart", "dry_run: false")
	page.lacks(t, "Inputs from")
}

func TestARunFromTheFormTicksTheBoxWhenItPostsTrueAfterFalse(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	res := a.runForm(url.Values{"inputs.note": {"x"}, "inputs.dry_run": {"false", "true"}})
	if got := a.loadTask(startedTask(t, res)).Prompt; got != "Ship x to staging on 2 shards, dry run true." {
		t.Errorf("prompt %q, want the box read as ticked", got)
	}
}

func TestARefusedInputComesBackOnTheFormBesideItsFieldWithEveryValueKept(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	res := a.runForm(url.Values{"inputs.env": {"production"}, "inputs.note": {"the cart"}, "inputs.shards": {"abc"}, "inputs.dry_run": {"false"}})
	res.has(t, http.StatusUnprocessableEntity, `id="runfields"`, `hx-swap-oob="true"`, `value="abc"`, `value="the cart"`, `<option value="production" selected`)
	res.has(t, http.StatusUnprocessableEntity, "is not a number.")
	inOrder(t, res.body, `name="inputs.shards"`, "is not a number.", `name="inputs.dry_run"`)
	if res.header.Get("HX-Reswap") != "none" {
		t.Errorf("HX-Reswap = %q, want none so the page stays as it is", res.header.Get("HX-Reswap"))
	}
	missing := a.runForm(url.Values{"inputs.note": {""}})
	missing.has(t, http.StatusUnprocessableEntity)
	inOrder(t, missing.body, `name="inputs.note"`, `input &#34;note&#34; is required.`, `name="inputs.shards"`)
}

func TestARefusedInputThePagePostedNoFieldForComesAsAToastBesideTheFields(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	res := a.runForm(url.Values{"inputs.env": {"production"}, "inputs.shards": {"2"}, "inputs.dry_run": {"false"}})
	res.has(t, http.StatusUnprocessableEntity, `id="runfields"`, `name="inputs.note"`, `class="os-toast"`, `is required. The saved task`)
	if res.header.Get("Moor-Answered") == "" {
		t.Errorf("the refusal lacks Moor-Answered, so the page cannot tell the portal answered")
	}
	for name, fields := range map[string]url.Values{
		"empty": {"inputs.note": {""}, "inputs.shards": {"2"}},
		"wrong": {"inputs.note": {"x"}, "inputs.shards": {"abc"}},
	} {
		res := a.runForm(fields)
		res.has(t, http.StatusUnprocessableEntity, `id="runfields"`)
		if strings.Contains(res.body, `class="os-toast"`) {
			t.Errorf("%s: a refusal beside a field the page drew also comes as a toast: %s", name, res.body)
		}
	}
}

func TestARefusedInputFromTheAPIKeepsItsWordsAndShowsNoForm(t *testing.T) {
	t.Parallel()
	a := shipApp(t)
	res := a.do(req{method: http.MethodPost, path: "/api/task-specs/ship/run", person: "Ken", json: true, body: `{"input":"example-org/shop-web","inputs":{"shards":"abc","note":"x"}}`})
	res.has(t, http.StatusUnprocessableEntity, `is not a number`, "shards (number; default 2)")
	res.lacks(t, "runfields")
}

func TestATaskThatWasGivenNoInputsListsNone(t *testing.T) {
	t.Parallel()
	a := inputsApp(t)
	a.do(get("Ken", "/tasks/71")).has(t, http.StatusOK)
	a.do(get("Ken", "/tasks/71")).lacks(t, "Inputs:", "Inputs from")
}
