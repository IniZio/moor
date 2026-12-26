package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// runFake is the Run button's service: it keeps each call, fails with err, and refuses a repository the sight cannot start on.
type runFake struct {
	SpecRunner
	calls []runCall
	err   error
}

type runCall struct {
	spec, input string
	on          domain.RunOn
	by          domain.Person
}

func (r *runFake) RunWith(_ context.Context, spec, input string, on domain.RunOn, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	r.calls = append(r.calls, runCall{spec, input, on, by})
	repo, perr := domain.ParseRepo(input)
	if perr != nil {
		return task.Outcome{}, fmt.Errorf("parse %q: %w", input, perr)
	}
	if why := sight.StartRefusal(repo); why != "" {
		return task.Outcome{}, &domain.CannotActError{Why: why}
	}
	return task.Outcome{Task: domain.Task{ID: "42", State: domain.Queued, Repo: repo}}, r.err
}

func manualSaved(name string, inputs ...domain.Input) domain.SpecFile {
	spec := domain.TaskSpec{Name: domain.SpecName(name), On: domain.On{WorkflowDispatch: &domain.DispatchOn{Inputs: inputs}}}
	return domain.SpecFile{File: domain.SavedSpecDir + name + ".yaml", Spec: spec, Version: 1}
}

func decodeJSON(t *testing.T, body string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("%q is not JSON: %v", body, err)
	}
}

func dflt(s string) *string { return &s }

func TestSavedTaskListGivesEachSavedTaskTheRunButtonStartsWithItsDeclaredInputs(t *testing.T) {
	g := newPersonRig()
	scheduled := domain.SpecFile{File: domain.SavedSpecDir + "nightly.yaml", Spec: domain.TaskSpec{Name: "nightly", On: domain.On{PullRequest: &domain.PullRequestOn{}}}, Version: 1}
	broken := domain.SpecFile{File: domain.SavedSpecDir + "broken.yaml", Problem: "line 3: not a key"}
	g.source = homeSpecs{[]domain.SpecFile{
		manualSaved("audit", domain.Input{Name: "env", Required: true, Options: []string{"staging", "prod"}}, domain.Input{Name: "count", Default: dflt("3")}, domain.Input{Name: "note"}),
		scheduled, broken, manualSaved("cleanup"),
	}}
	srv := g.toolPortal(t, nil)
	want := "audit\tenv (required, one of staging | prod)\tcount (default \"3\")\tnote\nnightly\ncleanup\n"
	for _, token := range []string{"mia.session", "ben.session", "cy.session"} {
		if text, isErr := asPerson(t, srv, token, "saved_task_list", nil); isErr || text != want {
			t.Errorf("%s: error %v, %q, want %q", token, isErr, text, want)
		}
	}
	_, page := status(t, http.MethodGet, srv.URL, "mia.session", "/api/task-specs", "")
	for _, name := range []string{"audit", "nightly", "cleanup"} {
		if !strings.Contains(page, `"name":"`+name+`"`) {
			t.Errorf("the list of saved tasks the page serves lacks %s: %s", name, page)
		}
	}
	g.source = homeSpecs{}
	if text, _ := asPerson(t, g.toolPortal(t, nil), "mia.session", "saved_task_list", nil); text != "no saved tasks to start\n" {
		t.Errorf("none: %q", text)
	}
}

func TestSavedTaskStartStartsWhatTheRunButtonStartsAndAnswersWithThePage(t *testing.T) {
	g := newPersonRig()
	run := &runFake{}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.Run = run })
	args := map[string]any{"spec": " audit ", "input": "example-org/shop-web", "inputs": map[string]any{"env": "prod"}, "harness": " grok ", "home_ref": "main"}
	text, isErr := asPerson(t, srv, "mia.session", "saved_task_start", args)
	if isErr || text != "task 42 is queued on example-org/shop-web: https://moor.test/tasks/42\n" {
		t.Errorf("error %v, %q", isErr, text)
	}
	want := runCall{"audit", "example-org/shop-web", domain.RunOn{Harness: "grok", HomeRef: "main", Inputs: map[string]string{"env": "prod"}}, "github.com/mia"}
	if len(run.calls) != 1 || run.calls[0].spec != want.spec || run.calls[0].input != want.input || run.calls[0].by != want.by ||
		run.calls[0].on.Harness != "grok" || run.calls[0].on.HomeRef != "main" || run.calls[0].on.Inputs["env"] != "prod" {
		t.Errorf("the runner was called with %+v, want %+v", run.calls, want)
	}
}

func TestSavedTaskStartRefusesInTheWordsOfTheRunRouteAndSeesTheSameCallers(t *testing.T) {
	g := newPersonRig()
	run := &runFake{}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.Run = run })
	for name, c := range map[string]struct {
		token string
		err   error
		input string
	}{
		"a reader":                   {"ben.session", nil, "example-org/shop-web"},
		"a caller who cannot see it": {"cy.session", nil, "example-org/shop-web"},
		"a saved task that is gone":  {"mia.session", domain.ErrNoSpec, "example-org/shop-web"},
		"an input it does not have":  {"mia.session", &domain.InputsError{Why: "there is no input \"colour\"", Declared: []domain.Input{{Name: "env", Required: true}}}, "example-org/shop-web"},
		"a bad agent name":           {"mia.session", domain.ErrBadHarness, "example-org/shop-web"},
		"an agent key it lacks":      {"mia.session", &domain.MissingKeyError{Agent: "grok", Key: "grok"}, "example-org/shop-web"},
		"an input that is none":      {"mia.session", nil, "not a repository"},
	} {
		run.err, run.calls = c.err, nil
		args := map[string]any{"spec": "audit", "input": c.input}
		text, isErr := asPerson(t, srv, c.token, "saved_task_start", args)
		code, body := status(t, http.MethodPost, srv.URL, c.token, "/api/task-specs/audit/run", `{"input":"`+c.input+`"}`)
		var sent struct{ Error string }
		decodeJSON(t, body, &sent)
		if !isErr || code < 400 || sent.Error == "" || text != sent.Error+"\n" {
			t.Errorf("%s: tool error %v %q, route %d %q", name, isErr, text, code, sent.Error)
		}
	}
	if n := slices.IndexFunc(run.calls, func(c runCall) bool { return c.by == "" }); n >= 0 {
		t.Errorf("a call with no person: %+v", run.calls[n])
	}
}
