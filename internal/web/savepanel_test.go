package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

// formRecorder is the parser of the saved task rig that keeps the form each save wrote.
type formRecorder struct {
	namedParser
	forms *[]domain.SpecForm
	names *[]string
}

func (f formRecorder) Apply(text, name string, form domain.SpecForm) (string, error) {
	*f.forms = append(*f.forms, form)
	*f.names = append(*f.names, name)
	return f.namedParser.Apply(text, name, form)
}

// startRecorder keeps the starts it was asked for.
type startRecorder struct{ in *[]task.StartInput }

func (s startRecorder) StartByPerson(_ context.Context, in task.StartInput) (task.Outcome, error) {
	*s.in = append(*s.in, in)
	return task.Outcome{Task: domain.Task{ID: in.ID, Repo: in.Repo}}, nil
}

type numbered struct {
	TaskReader
	n *int
}

func (t numbered) NextTaskID(context.Context) (domain.TaskID, error) {
	*t.n++
	return domain.TaskID(strconv.Itoa(*t.n)), nil
}

type saveRig struct {
	h      http.Handler
	table  *specTable
	forms  []domain.SpecForm
	names  []string
	starts []task.StartInput
	count  int
}

func newSaveRig(t *testing.T) *saveRig {
	t.Helper()
	g := &saveRig{table: newTable()}
	parser := formRecorder{forms: &g.forms, names: &g.names}
	deps := savedTaskDeps()
	deps.Machines = noMachines{}
	deps.TaskSpecs = taskspec.New(g.table, parser, fixedClock{})
	deps.SpecForms = parser
	deps.Specs = tableSpecs{g.table}
	deps.Repos = fakeRepos{}
	deps.Start = startRecorder{&g.starts}
	deps.Tasks = numbered{TaskReader: linkTasks{}, n: &g.count}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	g.h = h
	return g
}

// post sends form as Mia's htmx does.
func (g *saveRig) post(path string, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	return w
}

func panelForm(extra url.Values) url.Values {
	f := url.Values{"prompt": {"Check dependencies for known advisories"}, "name": {"Check dependencies"}, "repository": {"github.com/example-org/shop-web"}, "starts": {"hand"}}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

func TestSavingByHandMakesVersionOneOnTheRepositoryAndRunsNothing(t *testing.T) {
	g := newSaveRig(t)
	w := g.post("/api/task-specs", panelForm(nil))
	got := g.table.saved["tasks/check-dependencies.yaml"]
	if w.Code != http.StatusOK || len(got) != 1 || got[0].N != 1 {
		t.Fatalf("%d %s %+v", w.Code, w.Body, got)
	}
	f := g.forms[0]
	if !f.ByHand || f.PullRequest || f.Schedule != nil || f.Prompt != "Check dependencies for known advisories" || len(f.Repositories) != 1 || f.Repositories[0] != shopWeb {
		t.Errorf("form %+v", f)
	}
	if g.names[0] != "Check dependencies" || len(g.starts) != 0 {
		t.Errorf("name %q, %d starts", g.names[0], len(g.starts))
	}
	hasAll(t, w.Body.String(), ">Saved<", ">Check dependencies<", ">by hand</span>", ">nothing ran</span>", `href="/task-specs/check-dependencies"`)
}

func TestSavingForPullRequestsStartsOnPullRequests(t *testing.T) {
	g := newSaveRig(t)
	w := g.post("/api/task-specs", panelForm(url.Values{"starts": {"pr"}}))
	if w.Code != http.StatusOK || len(g.forms) != 1 || g.forms[0].ByHand || !g.forms[0].PullRequest || g.forms[0].Schedule != nil {
		t.Fatalf("%d %s %+v", w.Code, w.Body, g.forms)
	}
	hasAll(t, w.Body.String(), "on every pull request")
}

func TestSavingOnASchedulePutsTheZoneAndTheTimeInTheCron(t *testing.T) {
	for days, cron := range map[string]string{"weekdays": "30 9 * * 1-5", "every": "30 9 * * *", "mon": "30 9 * * 1", "sun": "30 9 * * 0"} {
		g := newSaveRig(t)
		w := g.post("/api/task-specs", panelForm(url.Values{"starts": {"schedule"}, "days": {days}, "time": {"09:30"}, "timezone": {"Asia/Hong_Kong"}}))
		if w.Code != http.StatusOK || len(g.forms) != 1 {
			t.Fatalf("%s: %d %s", days, w.Code, w.Body)
		}
		sc := g.forms[0].Schedule
		if sc == nil || sc.Cron != cron || sc.Timezone != "Asia/Hong_Kong" || g.forms[0].ByHand || len(g.forms[0].Repositories) != 1 {
			t.Errorf("%s: form %+v", days, g.forms[0])
		}
		hasAll(t, w.Body.String(), " 09:30</span>", ">nothing ran</span>")
	}
}

func TestAScheduleNeedsATimeOfDayAndAZoneThatExist(t *testing.T) {
	for name, extra := range map[string]url.Values{
		"time 9":       {"time": {"9:00"}, "timezone": {"Asia/Hong_Kong"}},
		"time 24":      {"time": {"24:00"}, "timezone": {"Asia/Hong_Kong"}},
		"zone":         {"time": {"09:00"}, "timezone": {"Mars/Base"}},
		"day":          {"time": {"09:00"}, "timezone": {"UTC"}, "days": {"someday"}},
		"no zone sent": {"time": {"09:00"}},
	} {
		g := newSaveRig(t)
		extra.Set("starts", "schedule")
		if w := g.post("/api/task-specs", panelForm(extra)); w.Code != http.StatusUnprocessableEntity || len(g.table.saved) != 0 {
			t.Errorf("%s: %d, %d saved", name, w.Code, len(g.table.saved))
		}
	}
}

func TestTheRunsAgentAndGitHubAccessGoToTheSavedTask(t *testing.T) {
	g := newSaveRig(t)
	w := g.post("/api/task-specs", panelForm(url.Values{"harness": {"grok"}, "forge": {"push,pull_request"}}))
	if w.Code != http.StatusOK || g.forms[0].Harness != "grok" || len(g.forms[0].Access) != 2 || g.forms[0].Access[0] != domain.ForgePush {
		t.Fatalf("%d %s %+v", w.Code, w.Body, g.forms)
	}
	for name, extra := range map[string]url.Values{"agent": {"harness": {"Not An Agent"}}, "access": {"forge": {"delete"}}} {
		if w := g.post("/api/task-specs", panelForm(extra)); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}

func TestAnEmptyPromptIsNotSaved(t *testing.T) {
	g := newSaveRig(t)
	for _, prompt := range []string{"", "  \n "} {
		w := g.post("/api/task-specs", panelForm(url.Values{"prompt": {prompt}}))
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Type a prompt to save it.") || len(g.table.saved) != 0 {
			t.Errorf("%q: %d %s", prompt, w.Code, w.Body)
		}
	}
}

func TestANameIsAtMostEightyCharactersAndNeedsALetterOrDigit(t *testing.T) {
	g := newSaveRig(t)
	long := strings.Repeat("a", 81)
	if w := g.post("/api/task-specs", panelForm(url.Values{"name": {long}})); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "80 characters") || len(g.table.saved) != 0 {
		t.Errorf("81 characters: %d %s", w.Code, w.Body)
	}
	if w := g.post("/api/task-specs", panelForm(url.Values{"name": {strings.Repeat("é", 81)}})); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("81 letters of 2 bytes: %d", w.Code)
	}
	for _, name := range []string{"", "  ", "!!!"} {
		if w := g.post("/api/task-specs", panelForm(url.Values{"name": {name}})); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%q: %d", name, w.Code)
		}
	}
	if w := g.post("/api/task-specs", panelForm(url.Values{"name": {strings.Repeat("a", 80)}})); w.Code != http.StatusOK {
		t.Errorf("80 characters: %d %s", w.Code, w.Body)
	}
}

func TestANameThatAnotherSavedTaskHasIsRefusedAndKeepsTheOldOne(t *testing.T) {
	g := newSaveRig(t)
	g.table.saved["tasks/check-dependencies.yaml"] = []domain.SettingsVersion{{N: 1, Text: "name: Old\nprompt: Keep me.\n"}}
	w := g.post("/api/task-specs", panelForm(nil))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "&#34;Check dependencies&#34; is already a saved task. Pick another name.") || !strings.Contains(w.Body.String(), `id="sf-sum"`) || !strings.Contains(w.Body.String(), `data-field="name"`) || len(g.table.saved["tasks/check-dependencies.yaml"]) != 1 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAPlainFormSaveGoesToTheSavedTask(t *testing.T) {
	g := newSaveRig(t)
	r := httptest.NewRequest(http.MethodPost, "/api/task-specs", strings.NewReader(panelForm(nil).Encode()))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/task-specs/check-dependencies" {
		t.Errorf("%d to %q", w.Code, w.Header().Get("Location"))
	}
}

func TestStartStillStartsATaskWithThePanelsFieldsPosted(t *testing.T) {
	g := newSaveRig(t)
	form := panelForm(url.Values{"harness": {"grok"}, "forge": {"read"}, "starts": {"schedule"}, "days": {"mon"}, "time": {"09:00"}, "timezone": {"UTC"}, "hero": {"1"}})
	w := g.post("/api/tasks", form)
	if w.Code != http.StatusOK || len(g.starts) != 1 || len(g.table.saved) != 0 {
		t.Fatalf("%d %s, %d starts, %d saved", w.Code, w.Body, len(g.starts), len(g.table.saved))
	}
	in := g.starts[0]
	if in.Harness != "grok" || in.Repo != shopWeb || in.Prompt != "Check dependencies for known advisories" || len(in.Forge) != 1 || in.Forge[0].Actions[0] != domain.ForgeRead {
		t.Errorf("start %+v", in)
	}
	if got := w.Header().Get("HX-Redirect"); got != "/tasks/1" {
		t.Errorf("HX-Redirect = %q, want /tasks/1", got)
	}
}

func TestHomeDrawsMoreOptionsAndThePanelClosedWithItsFieldsLabelled(t *testing.T) {
	g := newSaveRig(t)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	hasAll(t, w.Body.String(),
		`aria-label="More options" aria-expanded="false" aria-controls="sfpanel"`, `id="sfpanel"`,
		`>Agent</label>`, `>GitHub access</label>`, `>Save for later</h3>`, `>Name</label>`, "By hand", "Pull requests", "Schedule",
		"Type a prompt to save it.", ">Save without running</button>", ">Close</button>", `id="savelive"`)
	if strings.Contains(w.Body.String(), ">Options</button>") {
		t.Errorf("the old Options button is still on Home")
	}
}

func TestTheNoteSaysEveryAccessLevelInOneClauseAndNeverTwice(t *testing.T) {
	want := map[string]string{
		"default":           "claude, starts with this repository's usual GitHub access. Never merges.",
		"":                  "claude, no GitHub access. Never merges.",
		"read":              "claude, reads the repository. Never merges.",
		"push,pull_request": "claude, opens pull requests. Never merges.",
	}
	if len(runAccess) != len(want) {
		t.Fatalf("%d access options, %d notes", len(runAccess), len(want))
	}
	for _, a := range runAccess {
		got := runNote("claude", a)
		if got != want[a.Value] {
			t.Errorf("access %q: note %q, want %q", a.Value, got, want[a.Value])
		}
		if strings.Count(strings.ToLower(got), "access") > 1 || strings.Count(got, "pull request") > 1 {
			t.Errorf("access %q: %q says one thing twice", a.Value, got)
		}
		if len(got) > 80 {
			t.Errorf("access %q: %q is not short", a.Value, got)
		}
	}
}
