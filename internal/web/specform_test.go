package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// formSpecs stands in for the yamlfile adapter: it reads the texts it knows as their specs, refuses a text with "bad"
// in it, and writes the form by giving back the text Apply is set to give, noting the form and the text it got.
type formSpecs struct {
	mu    sync.Mutex
	specs map[string]domain.TaskSpec
	gives string
	got   domain.SpecForm
	onto  string
}

func (f *formSpecs) Parse(text string) (domain.TaskSpec, error) {
	if strings.Contains(text, "bad") {
		return domain.TaskSpec{}, &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Message: "on needs at least one event"}}}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.specs[text], nil
}

func (f *formSpecs) ParseOwn(string) (domain.OwnSpec, error) { return domain.OwnSpec{}, nil }

func (f *formSpecs) Apply(text, _ string, form domain.SpecForm) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got, f.onto = form, text
	return f.gives, nil
}

const reviewDoc = `# Owned by the platform team.
name: Review
repositories: [example-org/shop-web]
on:
  workflow_dispatch:
review: Check every row. # kept as typed
permissions:
  forge:
    ".": [read, push]
  hosts:
    - api.osv.dev: ["POST /v1/query"]
prompt: |
  List the outdated dependencies.
`

func reviewSpec(t *testing.T) domain.TaskSpec {
	t.Helper()
	web, err := domain.ParseRepo("example-org/shop-web")
	if err != nil {
		t.Fatal(err)
	}
	osv, err := domain.ParseHostPort("api.osv.dev")
	if err != nil {
		t.Fatal(err)
	}
	entry, err := domain.ParseEntry("POST /v1/query")
	if err != nil {
		t.Fatal(err)
	}
	return domain.TaskSpec{
		Name: "Review", Repositories: []domain.Repo{web}, On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "List the outdated dependencies.\n",
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}},
		Hosts: []domain.HostAllow{{Host: osv, Allow: []domain.Entry{entry}}},
	}
}

func formReplica(t *testing.T, spec domain.TaskSpec) (http.Handler, *specTable, *formSpecs) {
	t.Helper()
	return formReplicaAs(t, spec, "mia")
}

func formReplicaAs(t *testing.T, spec domain.TaskSpec, who domain.Person) (http.Handler, *specTable, *formSpecs) {
	t.Helper()
	table := newTable()
	forms := &formSpecs{specs: map[string]domain.TaskSpec{reviewDoc: spec}}
	s := &server{deps: Deps{TaskSpecs: taskspec.New(table, forms, fixedClock{}), SpecForms: forms, Run: noRun{}, Repos: installed{{Host: "github.com", Path: "example-org/shop-web"}}}}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, who)
			sight := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Push: true}}, FetchedAt: time.Now()}, "GitHub", time.Now())
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, sight)))
		})
	})
	s.taskSpecRoutes(r)
	if w := putTaskSpec(r, "0", reviewDoc); w.Code != http.StatusOK {
		t.Fatalf("seed: %d %s", w.Code, w.Body)
	}
	return r, table, forms
}

func (f *formSpecs) give(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gives = text
}

func formPut(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, taskSpecPath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

type noRun struct{ SpecRunner }

func TestASavedTaskPageStartsItFromItsOwnHeaderOnARepositoryFoundBySearch(t *testing.T) {
	t.Parallel()
	h, _, _ := formReplica(t, reviewSpec(t))
	body := call(h, http.MethodGet, "/task-specs/review", nil).Body.String()
	hasAll(t, body, `>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, `hx-post="/api/task-specs/Review/run"`, `id="rpick"`, `name="repository" value="github.com/example-org/shop-web"`, `hx-params="input,harness"`)
	if n := strings.Count(body, "<select"); n != 1 || !strings.Contains(body, `<select class="os-select-control" data-size="sm" name="harness"`) {
		t.Errorf("the Run menu has %d selects, want only the Agent one: the repository is a search, not a long select", n)
	}
}

func TestASavedTaskOpensAsRowsOfItsDocumentWithEditAsYAMLOneLinkAway(t *testing.T) {
	t.Parallel()
	h, _, _ := formReplica(t, reviewSpec(t))
	body := call(h, http.MethodGet, "/task-specs/review", nil).Body.String()
	hasAll(t, body, ">Review</h1>", "Saved task · edited by mia", `href="/task-specs/review?view=yaml"`, "Edit as YAML",
		"List the outdated dependencies.", `name="on" value="hand" checked`, `name="on" value="pr">`,
		`name="repo" value="github.com/example-org/shop-web" checked`, `name="access" value="push" checked`,
		`name="access" value="label">`, "api.osv.dev", "POST /v1/query", "Add host")
	if strings.Contains(body, "cm-host") || strings.Contains(body, "historybtn") {
		t.Fatalf("the form page draws the YAML editor: %s", body)
	}
	yaml := call(h, http.MethodGet, "/task-specs/review?view=yaml", nil).Body.String()
	hasAll(t, yaml, `>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, `hx-post="/api/task-specs/Review/run"`, "cm-host", "historybtn", "# Owned by the platform team.", `href="/task-specs/review"`, "Back to the form")
}

func TestASavedTaskNamesWhoEditedItByTheirEmailNotTheStoredIdentity(t *testing.T) {
	t.Parallel()
	const id = "8f3a9c2e41b7d605"
	h, _, _ := formReplicaAs(t, reviewSpec(t), "ada@example.com,"+id)
	for _, path := range []string{"/task-specs/review", "/task-specs/review?view=yaml", "/api/task-specs/review/versions"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		body := w.Body.String()
		if !strings.Contains(body, "ada@example.com") {
			t.Fatalf("%s does not name the editor: %s", path, body)
		}
		if strings.Contains(body, id) || strings.Contains(body, "ada@example.com,") {
			t.Fatalf("%s shows the stored identity near %q", path, body[max(0, strings.Index(body, id)-150):])
		}
	}
}

func TestSavingTheFormWritesItsFieldsOntoTheVersionItStartedFrom(t *testing.T) {
	t.Parallel()
	h, table, forms := formReplica(t, reviewSpec(t))
	edited := reviewDoc + "# edited\n"
	forms.give(edited)
	form := url.Values{
		"form": {"1"}, "base": {"1"}, "prompt": {"List and upgrade them.\r\n"}, "on": {"hand", "schedule"},
		"cron": {"0 9 * * 1"}, "timezone": {"Asia/Hong_Kong"}, "repo": {"github.com/example-org/shop-web"}, "access": {"read", "push"},
		"host": {"api.osv.dev"}, "newhost": {"registry.npmjs.org"},
	}
	w := formPut(h, form)
	hasAll(t, w.Body.String(), "Saved v2. Tasks that start from now on use it.", `id="formbase"`, `value="2"`)
	if got := table.saved["tasks/review.yaml"][1].Text; got != edited || forms.onto != reviewDoc {
		t.Fatalf("saved %q onto %q", got, forms.onto)
	}
	f := forms.got
	if f.Prompt != "List and upgrade them.\n" || !f.ByHand || f.PullRequest || f.Schedule == nil || f.Schedule.Timezone != "Asia/Hong_Kong" {
		t.Fatalf("read the form as %+v", f)
	}
	if len(f.Repositories) != 1 || len(f.Access) != 2 || len(f.Hosts) != 2 || f.Hosts[1].String() != "registry.npmjs.org" {
		t.Fatalf("read the lists as %+v", f)
	}
	form.Set("base", "2")
	hasAll(t, formPut(h, form).Body.String(), "No changes to save.")
}

func TestAFormTheValidatorRefusesShowsItsProblemsBesideTheForm(t *testing.T) {
	t.Parallel()
	h, table, forms := formReplica(t, reviewSpec(t))
	forms.give("a bad document")
	w := formPut(h, url.Values{"form": {"1"}, "base": {"1"}, "prompt": {"Check."}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `id="errs"`) || !strings.Contains(w.Body.String(), "on needs at least one event") || !strings.Contains(w.Body.String(), "Not saved. Fix the problem listed at the top of the form.") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := len(table.saved["tasks/review.yaml"]); n != 1 {
		t.Fatalf("saved %d versions", n)
	}
}

func TestADocumentTheFormCannotShowOpensAsYAMLAndSaysWhy(t *testing.T) {
	t.Parallel()
	spec := reviewSpec(t)
	spec.Forge = []domain.ForgeGrant{{Repo: spec.Repositories[0], Actions: []domain.ForgeAction{domain.ForgeRead}}}
	h, _, _ := formReplica(t, spec)
	body := call(h, http.MethodGet, "/task-specs/review", nil).Body.String()
	hasAll(t, body, "cm-host", "The form cannot show this saved task. It gives GitHub access on example-org/shop-web")
	if strings.Contains(body, "Back to the form") {
		t.Fatalf("links a form that cannot show it: %s", body)
	}
}
