package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

const cannotRunSentence = "example-org/ui-kit is a submodule of example-org/shop-web, but the GitHub App is not installed on it. " +
	"Install the App on it, or remove the submodule. A permissions line cannot help."

func cannotRun() error {
	return fmt.Errorf("start: %w", &domain.StartRefusedError{Reason: cannotRunSentence})
}

// cannotRunStart refuses every start as the task service does for a repository whose tasks cannot run.
type cannotRunStart struct{ TaskStarter }

func (cannotRunStart) StartByPerson(context.Context, task.StartInput) (task.Outcome, error) {
	return task.Outcome{}, cannotRun()
}

// cannotRunAct refuses every re-run as the task service does for a repository whose tasks cannot run.
type cannotRunAct struct{ TaskActions }

func (cannotRunAct) RetryAs(context.Context, domain.TaskID, domain.TaskID, domain.Person, string) (task.Outcome, error) {
	return task.Outcome{}, cannotRun()
}

func TestTheStartToolRefusesATaskThatCannotRunWithTheSentenceAndMakesNoTask(t *testing.T) {
	g := newPersonRig()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: g}, Services: fakeServices{}, Tasks: fakeTasks{g: g}, Start: cannotRunStart{}, Repos: fakeRepos{},
		TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: g.kb, Forge: &fakeForge{},
		Asks: g.asks, Act: liveSteer{g: g}, TaskSpecs: g.specs,
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := asPerson(t, timedServer(t, h), "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "Add a coupon field"})
	if want := cannotRunSentence + "\n"; !isErr || text != want {
		t.Errorf("error %v, %q; want %q", isErr, text, want)
	}
	if n := len(g.mem.Tasks()); n != 0 {
		t.Errorf("a refused start made %d tasks", n)
	}
}

// refusingRig is the saved task page's portal with a start and a re-run that refuse every task.
func refusingRig(t *testing.T) http.Handler {
	t.Helper()
	table := newTable()
	deps := savedTaskDeps()
	deps.Machines = noMachines{}
	deps.TaskSpecs = taskspec.New(table, namedParser{}, fixedClock{})
	deps.SpecForms = namedParser{}
	deps.Specs = tableSpecs{table}
	deps.Repos = fakeRepos{}
	deps.Start = cannotRunStart{}
	deps.Act = cannotRunAct{}
	n := 0
	deps.Tasks = numbered{TaskReader: linkTasks{}, n: &n}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func post(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheNewTaskFormRefusesATaskThatCannotRunWithTheSentence(t *testing.T) {
	w := post(refusingRig(t), "/api/tasks", url.Values{"prompt": {"Add a coupon field"}, "repository": {"github.com/example-org/shop-web"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), cannotRunSentence) {
		t.Fatalf("%d %s, want 422 and the sentence", w.Code, w.Body)
	}
}

func TestARerunOfAPromptTaskRefusesWithTheSentenceNotTheEndedTaskLine(t *testing.T) {
	w := post(refusingRig(t), "/api/tasks/7/retry", nil)
	body := w.Body.String()
	if !strings.Contains(body, cannotRunSentence) || strings.Contains(body, reRunRefused) {
		t.Fatalf("%d %s, want the sentence and not %q", w.Code, body, reRunRefused)
	}
}

func TestARunAndATryRefuseATaskThatCannotRunWithTheSentence(t *testing.T) {
	for name, refuse := range map[string]func(error) (string, int){"a Run": runRefusal, "a Try": tryRefusal} {
		got, status := refuse(fmt.Errorf("start Regression: %w", cannotRun()))
		if got != cannotRunSentence || status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %q, %d; want the sentence and 422", name, got, status)
		}
	}
	got, _ := tryRefusal(&domain.StartRefusedError{Reason: cannotRunSentence, Case: "example-org/shop-lib"})
	if want := "case example-org/shop-lib: " + cannotRunSentence; got != want {
		t.Errorf("a Try refused at a case: %q, want %q", got, want)
	}
}
