package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// savedTasks is the tasks a store has, by id.
type savedTasks struct {
	TaskReader
	by map[domain.TaskID]domain.Task
}

func (s savedTasks) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	if t, ok := s.by[id]; ok {
		return t, nil
	}
	return domain.Task{}, fmt.Errorf("task %s: %w", id, domain.ErrNotFound)
}

// domainParser reads a document as one prompt and checks it with the domain's own template rules, a refusal as the
// lines a person reads. The portal reads YAML first, which the task spec service tests cover.
type domainParser struct{}

func problemOf(err error) error {
	return &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 1, Message: err.Error()}}}
}

func (domainParser) Parse(text string) (domain.TaskSpec, error) {
	spec := domain.TaskSpec{Name: "x", Prompt: text, On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}}
	if err := spec.Validate(); err != nil {
		return spec, problemOf(err)
	}
	return spec, nil
}

func (domainParser) ParseOwn(text string) (domain.OwnSpec, error) {
	spec := domain.OwnSpec{Name: "x", Prompt: text, On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}}
	if err := spec.Validate(); err != nil {
		return spec, problemOf(err)
	}
	return spec, nil
}

const (
	ownV1 = "name: Add a coupon field\non:\n  workflow_dispatch:\nprompt: Add a coupon field.\n"
	ownV2 = "name: Add a coupon field\non:\n  workflow_dispatch:\nprompt: Add a coupon field, then test it.\n"
	slash = "/api/tasks/41/save-as"
)

// saveAsRig is a portal replica over table, as person, with task 41 on a repository the person sees. The service
// parses documents as the portal does.
func saveAsRig(table *specTable, person domain.Person, seen bool) http.Handler {
	task := taskIn("41", domain.Done)
	task.SpecVersion = 1
	access := []domain.RepoAccess(nil)
	if seen {
		access = append(access, domain.RepoAccess{Repo: task.Repo})
	}
	tasks := savedTasks{by: map[domain.TaskID]domain.Task{"41": task, "40": taskIn("40", domain.Done)}}
	s := &server{deps: Deps{Tasks: tasks, TaskSpecs: taskspec.New(table, domainParser{}, fixedClock{})}}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, person)
			sight := domain.SightOf(domain.Reach{Repos: access, FetchedAt: time.Now()}, "GitHub", time.Now())
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, sight)))
		})
	})
	s.taskSpecRoutes(r)
	return r
}

func withOwnSpec(table *specTable, id domain.TaskID, texts ...string) *specTable {
	for i, text := range texts {
		table.saved[domain.OwnSpecFile(id)] = append(table.saved[domain.OwnSpecFile(id)], domain.SettingsVersion{N: i + 1, Text: text})
	}
	return table
}

func saveAs(h http.Handler, path, slug string, htmx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{"slug": {slug}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestSaveAsStoresTheNewestOwnTextAsVersionOneOfTheSavedTask(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1, ownV2)
	h := saveAsRig(table, "mia", true)
	w := saveAs(h, slash, "coupons", false)
	var got struct {
		Slug, URL string
		Version   int
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Slug != "coupons" || got.URL != "/task-specs/coupons" || got.Version != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	saved := table.saved["tasks/coupons.yaml"]
	if len(saved) != 1 || saved[0].Text != ownV2 || saved[0].Note != "saved from task 41" || saved[0].SavedBy != "mia" || saved[0].N != 1 {
		t.Fatalf("stored %+v, want v1 of the newest own text, noted, saved by mia", saved)
	}
	if len(table.saved["task/41"]) != 2 {
		t.Fatalf("the task's own spec changed: %+v", table.saved["task/41"])
	}
}

func TestSaveAsFromThePageGoesToTheSavedTask(t *testing.T) {
	h := saveAsRig(withOwnSpec(newTable(), "41", ownV1), "mia", true)
	w := saveAs(h, slash, "coupons", true)
	if w.Code != http.StatusOK || w.Header().Get("HX-Redirect") != "/task-specs/coupons" {
		t.Fatalf("%d %v, want a redirect to /task-specs/coupons", w.Code, w.Header())
	}
}

func TestASavedTaskSavedAsIsReadBackByTheEditorRoutes(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	if w := saveAs(saveAsRig(table, "mia", true), slash, "coupons", false); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	other := taskSpecReplica(table, "noor")
	if got := decodeTaskSpec(t, call(other, http.MethodGet, "/api/task-specs/coupons", nil)); got.Version != 1 || got.Text != ownV1 {
		t.Fatalf("another replica reads %+v", got)
	}
	if w := call(other, http.MethodPut, "/api/task-specs/coupons", url.Values{"base": {"1"}, "text": {ownV2}}); w.Code != http.StatusOK {
		t.Fatalf("the editor saves v2 on it: %d %s", w.Code, w.Body)
	}
}

func TestSaveAsOfASlugWithARowIsRefusedWithOneSentenceAndALink(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	if w := putTaskSpec(taskSpecReplica(table, "noor"), "0", ownV2); w.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	refusedAsTaken(t, saveAsRig(table, "mia", true))
	if w := call(taskSpecReplica(table, "noor"), http.MethodDelete, "/api/task-specs/review?base=1", nil); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	refusedAsTaken(t, saveAsRig(table, "mia", true))
	if got := table.saved["tasks/review.yaml"]; len(got) != 2 || got[0].Text != ownV2 {
		t.Fatalf("the saved task changed: %+v", got)
	}
}

func refusedAsTaken(t *testing.T, h http.Handler) {
	t.Helper()
	w := saveAs(h, slash, "review", false)
	var got struct{ Error, URL string }
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.URL != "/task-specs/review" || strings.Count(got.Error, ".") != 1 || !strings.Contains(got.Error, "review") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	page := saveAs(h, slash, "review", true)
	if page.Code != http.StatusConflict || !strings.Contains(page.Body.String(), `href="/task-specs/review"`) || page.Header().Get("HX-Reswap") != "none" {
		t.Fatalf("page: %d %v %s", page.Code, page.Header(), page.Body)
	}
}

func TestSaveAsOfTextOnlyAnOwnSpecAllowsIsRefusedWithTheCheckersWordsAndSavesNothing(t *testing.T) {
	literal := domain.OwnSpecText(domain.OwnSpecForm{Prompt: "say ${{ not closed"})
	table := withOwnSpec(newTable(), "41", literal)
	h := saveAsRig(table, "mia", true)
	w := saveAs(h, slash, "coupons", false)
	var got struct{ Error string }
	if w.Code != http.StatusUnprocessableEntity || json.Unmarshal(w.Body.Bytes(), &got) != nil || !strings.Contains(got.Error, "not closed with }}") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if page := saveAs(h, slash, "coupons", true); page.Code != http.StatusUnprocessableEntity || !strings.Contains(page.Body.String(), "not closed with }}") || page.Header().Get("HX-Reswap") != "none" {
		t.Fatalf("page: %d %v %s", page.Code, page.Header(), page.Body)
	}
	if len(table.saved["tasks/coupons.yaml"]) != 0 || len(table.saved["task/41"]) != 1 || table.saved["task/41"][0].Text != literal {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestSaveAsOfATaskStartedBeforeOwnSpecsSaysItHasNoStoredSpec(t *testing.T) {
	table := newTable()
	h := saveAsRig(table, "mia", true)
	w := saveAs(h, slash, "coupons", false)
	var got struct{ Error string }
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Error != "This task has no stored copy of its saved task, so there is nothing to save." {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if page := saveAs(h, "/api/tasks/40/save-as", "coupons", true); page.Code != http.StatusConflict || !strings.Contains(page.Body.String(), "no stored copy") {
		t.Fatalf("page: %d %s", page.Code, page.Body)
	}
	if len(table.saved) != 0 {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestSaveAsRefusesABadSlugBeforeAnythingIsSaved(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	h := saveAsRig(table, "mia", true)
	for _, slug := range []string{"", "Coupons", "a b", "a/b", "coupons.yaml"} {
		w := saveAs(h, slash, slug, false)
		var got struct{ Error string }
		if w.Code != http.StatusUnprocessableEntity || json.Unmarshal(w.Body.Bytes(), &got) != nil || !strings.Contains(got.Error, "lowercase letters, digits and dashes") {
			t.Errorf("slug %q: %d %s", slug, w.Code, w.Body)
		}
	}
	if len(table.saved) != 1 {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestAServiceTokenCannotSaveATaskAsAndGetsTheEditorsWords(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	w := saveAs(saveAsRig(table, "service:agent", true), slash, "coupons", false)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), msgOnlyPeople) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	put := call(taskSpecReplica(table, "service:agent"), http.MethodPut, "/api/task-specs/coupons", url.Values{"base": {"0"}, "text": {ownV1}})
	if put.Code != w.Code || put.Body.String() != w.Body.String() {
		t.Fatalf("the editor says %d %q, save as says %d %q", put.Code, put.Body, w.Code, w.Body)
	}
	if len(table.saved) != 1 {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestOnlyAPersonWhoSeesTheTaskCanSaveItAs(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	if w := saveAs(saveAsRig(table, "mia", false), slash, "coupons", false); w.Code != http.StatusNotFound {
		t.Fatalf("a person who does not see the task: %d %s", w.Code, w.Body)
	}
	if w := saveAs(saveAsRig(table, "mia", true), "/api/tasks/99/save-as", "coupons", false); w.Code != http.StatusNotFound {
		t.Fatalf("a task that does not exist: %d %s", w.Code, w.Body)
	}
	if len(table.saved) != 1 {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestTwoReplicasSavingTheSameSlugLeaveOneSavedTask(t *testing.T) {
	table := withOwnSpec(withOwnSpec(newTable(), "41", ownV1), "40", ownV2)
	a, b := saveAsRig(table, "mia", true), saveAsRig(table, "noor", true)
	first, second := saveAs(a, slash, "coupons", false), saveAs(b, "/api/tasks/40/save-as", "coupons", false)
	if first.Code != http.StatusOK || second.Code != http.StatusConflict {
		t.Fatalf("first %d %s, second %d %s", first.Code, first.Body, second.Code, second.Body)
	}
	if got := table.saved["tasks/coupons.yaml"]; len(got) != 1 || got[0].Text != ownV1 || got[0].SavedBy != "mia" {
		t.Fatalf("stored %+v", got)
	}
}

// A replica without the route, as the old build is beside the new one, answers a save as with not found and writes
// nothing, so a person who retries lands on a replica that has it.
func TestAReplicaWithoutTheSaveAsRouteSavesNothing(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	old := chi.NewRouter()
	(&server{deps: Deps{}}).taskSpecRoutes(old)
	if w := saveAs(old, slash, "coupons", false); w.Code != http.StatusNotFound || len(table.saved) != 1 {
		t.Fatalf("%d", w.Code)
	}
	if w := saveAs(saveAsRig(table, "mia", true), slash, "coupons", false); w.Code != http.StatusOK {
		t.Fatalf("the retry: %d %s", w.Code, w.Body)
	}
}

// A portal restart between a save as and its answer leaves the person retrying the same request on a new process.
func TestARetryOfASaveAsAfterARestartMakesNoSecondVersion(t *testing.T) {
	table := withOwnSpec(newTable(), "41", ownV1)
	if w := saveAs(saveAsRig(table, "mia", true), slash, "coupons", false); w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	w := saveAs(saveAsRig(table, "mia", true), slash, "coupons", false)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "/task-specs/coupons") || len(table.saved["tasks/coupons.yaml"]) != 1 {
		t.Fatalf("the replay: %d %s", w.Code, w.Body)
	}
}

// saveAsPage is the Run page of task 41, drawn with a task spec service when it has one.
func saveAsPage(t *testing.T, specVersion int, service bool) string {
	t.Helper()
	task, rows := answered()
	task.ID, task.SpecVersion, task.Spec = "41", specVersion, nil
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}}
	if service {
		deps.TaskSpecs = taskspec.New(newTable(), domainParser{}, fixedClock{})
	}
	code, body := pageAt(t, deps, "/tasks/41")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	return body
}

func TestTheRunPageOffersSaveAsATaskOnATaskWithAStoredOwnSpec(t *testing.T) {
	body := saveAsPage(t, 1, true)
	hasAll(t, body, `hx-post="/api/tasks/41/save-as"`, "Save as a task", `name="slug"`)
}

func TestSaveAsIsOneButtonThatRevealsTheNameField(t *testing.T) {
	body := saveAsPage(t, 1, true)
	head, rest, _ := strings.Cut(body, "<details class=\"saveas\"")
	if rest == "" {
		t.Fatalf("no reveal: %s", head)
	}
	reveal, _, _ := strings.Cut(rest, "</details>")
	summary := strings.Index(reveal, "<summary")
	field := strings.Index(reveal, `name="slug"`)
	if summary < 0 || field < summary || strings.Count(reveal, "Save as a task") != 1 {
		t.Fatalf("the button must come first and be the only one: %s", reveal)
	}
	hasAll(t, reveal, `placeholder="name, like coupon-field"`, ">Save</button>", "Escape")
	if strings.Contains(head, `name="slug"`) {
		t.Fatalf("the name field is on the page before the button is pressed")
	}
}

func TestTheRunPageHidesSaveAsATaskWhenThereIsNoOwnSpecOrNoSpecService(t *testing.T) {
	for name, body := range map[string]string{"started before own specs": saveAsPage(t, 0, true), "no spec service": saveAsPage(t, 1, false)} {
		if strings.Contains(body, "save-as") || strings.Contains(body, "Save as a task") {
			t.Errorf("%s: the page offers save as", name)
		}
	}
}
