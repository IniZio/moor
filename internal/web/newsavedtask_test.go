package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// namedParser reads the two lines a saved task needs here, name and prompt, and refuses a text that lacks one.
type namedParser struct{}

func keyLine(text, key string) string {
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, key+": "); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

func (namedParser) Parse(text string) (domain.TaskSpec, error) {
	spec := domain.TaskSpec{Name: domain.SpecName(keyLine(text, "name")), Prompt: keyLine(text, "prompt")}
	if spec.Prompt == "" {
		return spec, &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 1, Message: "prompt is missing"}}}
	}
	return spec, nil
}

// Apply writes the form onto a document the way the adapter does for one with no text: the name it is given, then the prompt.
func (namedParser) Apply(text, name string, f domain.SpecForm) (string, error) {
	if text != "" {
		return text, nil
	}
	return "name: " + name + "\nprompt: " + f.Prompt + "\n", nil
}

func (namedParser) ParseOwn(string) (domain.OwnSpec, error) { return domain.OwnSpec{}, nil }

// tableSpecs lists the saved tasks of a table that were not deleted, as the portal's store lists them.
type tableSpecs struct{ table *specTable }

func (l tableSpecs) TaskSpecs(context.Context) ([]domain.SpecFile, error) {
	var out []domain.SpecFile
	for file, vs := range l.table.saved {
		if text := vs[len(vs)-1].Text; text != "" {
			out = append(out, domain.SpecFile{File: file, Spec: domain.TaskSpec{Name: domain.SpecName(keyLine(text, "name"))}})
		}
	}
	return out, nil
}

// newTaskRig is the portal as Mia sees it over table, with the saved task editor and the list of saved tasks.
func newTaskRig(t *testing.T, table *specTable) http.Handler {
	t.Helper()
	deps := savedTaskDeps()
	deps.Machines = noMachines{}
	deps.TaskSpecs = taskspec.New(table, namedParser{}, fixedClock{})
	deps.SpecForms = namedParser{}
	deps.Specs = tableSpecs{table}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func asMia(h http.Handler, method, target string, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func askNewTask(h http.Handler, name string) *httptest.ResponseRecorder {
	return asMia(h, http.MethodGet, "/task-specs?"+url.Values{"name": {name}}.Encode(), nil)
}

// editorAsked is where the control sends a name that makes a saved task.
func editorAsked(t *testing.T, h http.Handler, name string) string {
	t.Helper()
	w := askNewTask(h, name)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || to == "" {
		t.Fatalf("%q: %d, want a redirect to the editor", name, w.Code)
	}
	return to
}

func TestTheSavedTasksPageOffersANewSavedTaskThatAsksForOneName(t *testing.T) {
	w := asMia(newTaskRig(t, newTable()), http.MethodGet, "/task-specs", nil)
	body := w.Body.String()
	hasAll(t, body, ">New saved task</summary>", `<label for="newtask-name">Name</label>`, `name="name"`, `action="/task-specs"`)
	form := body[strings.Index(body, `<details id="newtask"`):]
	if n := strings.Count(form[:strings.Index(form, "</details>")], "<input"); n != 1 {
		t.Errorf("%d fields, want the one name", n)
	}
	if strings.Contains(body, "newtask-problem") {
		t.Errorf("a sentence of refusal before any name was asked")
	}
}

func TestANameLeadsToTheEditorOfTheSavedTaskItNames(t *testing.T) {
	h := newTaskRig(t, newTable())
	for name, slug := range map[string]string{
		"Weekly dependency check": "weekly-dependency-check",
		"  PR   Evidence 2!  ":    "pr-evidence-2",
		"Check_the-API/v2":        "check-the-api-v2",
	} {
		w := askNewTask(h, name)
		want := "/task-specs/" + slug + "?name="
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), want) {
			t.Errorf("%q: %d to %q, want the editor of %s", name, w.Code, w.Header().Get("Location"), slug)
		}
	}
}

func TestTheEditorOfANewSavedTaskIsTheFormAndCarriesTheNameTypedWithNoTextOfItsOwn(t *testing.T) {
	h := newTaskRig(t, newTable())
	w := asMia(h, http.MethodGet, editorAsked(t, h, `Fix: the "login" bug`), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	hasAll(t, w.Body.String(), `id="specform"`, `>Fix: the &#34;login&#34; bug</h1>`, `name="name" value="Fix: the &#34;login&#34; bug"`, "Saved task · not saved yet")
	plain := asMia(h, http.MethodGet, "/task-specs/never-asked", nil)
	if plain.Code != http.StatusOK || strings.Contains(plain.Body.String(), `name="name"`) {
		t.Errorf("an editor opened with no name carries none: %d", plain.Code)
	}
}

func TestTheNameTypedNeverRenamesASavedTaskThatHasAVersion(t *testing.T) {
	table := newTable()
	table.saved["tasks/old.yaml"] = []domain.SettingsVersion{{N: 1, Text: "name: Old\nprompt: Do it.\n"}}
	w := asMia(newTaskRig(t, table), http.MethodGet, "/task-specs/old?name=Other", nil)
	if strings.Contains(w.Body.String(), "Other") {
		t.Errorf("the editor of a saved task shows the name asked for")
	}
}

func TestANameWithNoLetterOrDigitIsRefusedNextToTheField(t *testing.T) {
	h := newTaskRig(t, newTable())
	for _, name := range []string{"", "   ", "!!!", "週報"} {
		w := askNewTask(h, name)
		body := w.Body.String()
		hasAll(t, body, "Give it a name with at least one letter (a to z) or digit.", `id="newtask-problem"`, `<details id="newtask" class="menu relative inline-flex" open>`)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, ">Saved tasks</h1>") {
			t.Errorf("%q: %d, want the page again", name, w.Code)
		}
	}
}

func TestATakenNameIsRefusedNextToTheFieldAndKeptInIt(t *testing.T) {
	table := newTable()
	table.saved["tasks/pr-evidence.yaml"] = []domain.SettingsVersion{{N: 1, Text: "name: PR evidence\nprompt: x\n"}, {N: 2}}
	w := askNewTask(newTaskRig(t, table), "PR Evidence")
	hasAll(t, w.Body.String(), "pr-evidence is already a saved task, so pick another name.", `value="PR Evidence"`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("%d", w.Code)
	}
}

func TestSavingFromTheEditorOfANewSavedTaskMakesVersionOneNamedAsTypedAndTheListShowsIt(t *testing.T) {
	table := newTable()
	h := newTaskRig(t, table)
	to := editorAsked(t, h, "Weekly dependency check")
	form := url.Values{"form": {"1"}, "base": {"0"}, "name": {"Weekly dependency check"}, "prompt": {"List the open alerts."}}
	w := asMia(h, http.MethodPut, "/api/task-specs/weekly-dependency-check", form)
	got := table.saved["tasks/weekly-dependency-check.yaml"]
	if w.Code != http.StatusOK || len(got) != 1 || got[0].N != 1 || !strings.HasPrefix(got[0].Text, "name: Weekly dependency check\n") {
		t.Fatalf("save from %s: %d %s %+v", to, w.Code, w.Body, got)
	}
	list := asMia(h, http.MethodGet, "/task-specs", nil)
	hasAll(t, list.Body.String(), `href="/task-specs/weekly-dependency-check"`, ">Weekly dependency check</a>")
	if again := askNewTask(h, "Weekly dependency check"); again.Code != http.StatusUnprocessableEntity {
		t.Errorf("the name asked again: %d", again.Code)
	}
}
