package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// specTable is the task_specs table as the service sees it: one list of versions per file, shared by every replica.
type specTable struct {
	mu    sync.Mutex
	saved map[string][]domain.SettingsVersion
}

func (m *specTable) LatestTaskSpec(_ context.Context, f string) (domain.SettingsVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vs := m.saved[f]
	if len(vs) == 0 {
		return domain.SettingsVersion{}, domain.ErrNotFound
	}
	return vs[len(vs)-1], nil
}

func (m *specTable) TaskSpecVersions(_ context.Context, f string) ([]domain.SettingsVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vs := slices.Clone(m.saved[f])
	slices.Reverse(vs)
	return vs, nil
}

func (m *specTable) SaveTaskSpec(_ context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.saved[w.File]) != w.Base {
		return domain.SettingsVersion{}, domain.ErrStaleSettings
	}
	v := domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}
	m.saved[w.File] = append(m.saved[w.File], v)
	return v, nil
}

func (m *specTable) LiveTaskSpecs(context.Context) ([]domain.StoredSpec, error) { return nil, nil }

type badLineParser struct{}

func (badLineParser) Parse(text string) (domain.TaskSpec, error) {
	if strings.Contains(text, "bad") {
		return domain.TaskSpec{}, &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 1, Message: "bad line"}}}
	}
	return domain.TaskSpec{}, nil
}

func (badLineParser) ParseOwn(text string) (domain.OwnSpec, error) {
	if strings.Contains(text, "bad") {
		return domain.OwnSpec{}, &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 1, Message: "bad line"}}}
	}
	return domain.OwnSpec{}, nil
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC) }

// taskSpecReplica serves the task spec routes to person over table, as one portal replica does. A person reaches no
// repository: a saved task is not on one.
func taskSpecReplica(table *specTable, person domain.Person) http.Handler {
	return taskSpecReplicaOn(Config{}, table, person)
}

func taskSpecReplicaOn(cfg Config, table *specTable, person domain.Person) http.Handler {
	s := &server{cfg: cfg, deps: Deps{TaskSpecs: taskspec.New(table, badLineParser{}, fixedClock{})}}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, person)
			sight := domain.SightOf(domain.Reach{FetchedAt: time.Now()}, "GitHub", time.Now())
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, sight)))
		})
	})
	s.taskSpecRoutes(r)
	return r
}

func newTable() *specTable { return &specTable{saved: map[string][]domain.SettingsVersion{}} }

const taskSpecPath = "/api/task-specs/review"

func putTaskSpec(h http.Handler, base, text string) *httptest.ResponseRecorder {
	return call(h, http.MethodPut, taskSpecPath, url.Values{"base": {base}, "text": {text}})
}

type taskSpecBody struct {
	Version, Newest int
	Text            string
}

func decodeTaskSpec(t *testing.T, w *httptest.ResponseRecorder) taskSpecBody {
	t.Helper()
	var got taskSpecBody
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return got
}

func TestASavedTaskSpecIsReadBackAndVersioned(t *testing.T) {
	h := taskSpecReplica(newTable(), "mia")
	if got := decodeTaskSpec(t, call(h, http.MethodGet, taskSpecPath, nil)); got.Version != 0 || got.Text != "" {
		t.Fatalf("a spec never saved: %+v", got)
	}
	if w := putTaskSpec(h, "0", "name: Review\n"); w.Code != 200 {
		t.Fatalf("first save: %d %s", w.Code, w.Body)
	}
	if got := decodeTaskSpec(t, call(h, http.MethodGet, taskSpecPath, nil)); got.Version != 1 || got.Text != "name: Review\n" {
		t.Fatalf("after the save: %+v", got)
	}
	var versions []jsonVersion
	if w := call(h, http.MethodGet, taskSpecPath+"/versions", nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &versions) != nil || len(versions) != 1 || versions[0].SavedBy != "mia" {
		t.Fatalf("versions: %d %s", w.Code, w.Body)
	}
	if w := putTaskSpec(h, "1", "name: Review\n"); w.Code != 200 || !strings.Contains(w.Body.String(), `"unchanged":true`) {
		t.Fatalf("the same text again: %d %s", w.Code, w.Body)
	}
}

func TestASaveOnAnOlderVersionAnswers409WithTheNewestVersionAndText(t *testing.T) {
	h := taskSpecReplica(newTable(), "mia")
	putTaskSpec(h, "0", "a: 1\n")
	putTaskSpec(h, "1", "a: 2\n")
	w := putTaskSpec(h, "1", "a: 3\n")
	if got := decodeTaskSpec(t, w); w.Code != http.StatusConflict || got.Newest != 2 || got.Version != 2 || got.Text != "a: 2\n" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAnInvalidTaskSpecAnswers422WithItsLinesAndSavesNothing(t *testing.T) {
	table := newTable()
	h := taskSpecReplica(table, "mia")
	if w := putTaskSpec(h, "0", "bad\n"); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "bad line") || len(table.saved) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if c := call(h, http.MethodPost, taskSpecPath+"/check", url.Values{"base": {"0"}, "text": {"bad\n"}}); c.Code != 200 || !strings.Contains(c.Body.String(), "bad line") {
		t.Fatalf("check: %d %s", c.Code, c.Body)
	}
	if c := call(h, http.MethodPost, taskSpecPath+"/check", url.Values{"base": {"0"}, "text": {"fine\n"}}); c.Code != 200 || strings.Contains(c.Body.String(), "bad line") {
		t.Fatalf("check of a good text: %d %s", c.Code, c.Body)
	}
}

func TestANewSlugThatIsNotLowercaseLettersDigitsAndDashesIsRefusedWithSaveAsSentence(t *testing.T) {
	table := newTable()
	h := taskSpecReplica(table, "mia")
	for _, slug := range []string{"Bad_Name", "a.b", "UPPER"} {
		put := call(h, http.MethodPut, "/api/task-specs/"+slug, url.Values{"base": {"0"}, "text": {"a: 1\n"}})
		if put.Code != http.StatusUnprocessableEntity || !strings.Contains(put.Body.String(), msgBadSlug) {
			t.Errorf("save of %q: %d %s", slug, put.Code, put.Body)
		}
		del := call(h, http.MethodDelete, "/api/task-specs/"+slug+"?base=0", nil)
		if del.Code != http.StatusUnprocessableEntity || !strings.Contains(del.Body.String(), msgBadSlug) {
			t.Errorf("delete of %q: %d %s", slug, del.Code, del.Body)
		}
	}
	if len(table.saved) != 0 {
		t.Fatalf("stored %+v", table.saved)
	}
}

func TestASlugThatAlreadyHasARowKeepsWorkingWhateverItsShape(t *testing.T) {
	table := newTable()
	table.saved["tasks/Old_Name.yaml"] = []domain.SettingsVersion{{N: 1, Text: "a: 1\n"}}
	h := taskSpecReplica(table, "mia")
	if w := call(h, http.MethodPut, "/api/task-specs/Old_Name", url.Values{"base": {"1"}, "text": {"a: 2\n"}}); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodDelete, "/api/task-specs/Old_Name?base=2", nil); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := len(table.saved["tasks/Old_Name.yaml"]); got != 3 {
		t.Fatalf("versions: %d", got)
	}
}

func TestDeleteSavesAnEmptyVersionOnTheBaseAndKeepsTheHistory(t *testing.T) {
	h := taskSpecReplica(newTable(), "mia")
	putTaskSpec(h, "0", "a: 1\n")
	if w := call(h, http.MethodDelete, taskSpecPath, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a delete naming no base: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodDelete, taskSpecPath+"?base=0", nil); w.Code != http.StatusConflict {
		t.Fatalf("a delete on an old base: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodDelete, taskSpecPath+"?base=1", nil); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := decodeTaskSpec(t, call(h, http.MethodGet, taskSpecPath, nil)); got.Version != 2 || got.Text != "" {
		t.Fatalf("after the delete: %+v", got)
	}
	var versions []jsonVersion
	if w := call(h, http.MethodGet, taskSpecPath+"/versions", nil); json.Unmarshal(w.Body.Bytes(), &versions) != nil || len(versions) != 2 {
		t.Fatalf("the history after a delete: %s", w.Body)
	}
}

func TestAnyPersonSavesATaskSpecAndAServiceTokenOnlyReadsIt(t *testing.T) {
	table := newTable()
	if w := putTaskSpec(taskSpecReplica(table, "ann"), "0", "a: 1\n"); w.Code != 200 {
		t.Fatalf("a person who reaches no repository saves: %d %s", w.Code, w.Body)
	}
	token := taskSpecReplica(table, domain.ServicePerson("ci"))
	if w := putTaskSpec(token, "1", "a: 2\n"); w.Code != http.StatusForbidden {
		t.Fatalf("service token save: %d %s", w.Code, w.Body)
	}
	if w := call(token, http.MethodDelete, taskSpecPath+"?base=1", nil); w.Code != http.StatusForbidden {
		t.Fatalf("service token delete: %d %s", w.Code, w.Body)
	}
	if w := call(token, http.MethodGet, taskSpecPath, nil); w.Code != 200 {
		t.Fatalf("a service token reads it: %d", w.Code)
	}
	if len(table.saved["tasks/review.yaml"]) != 1 {
		t.Fatalf("versions: %d", len(table.saved["tasks/review.yaml"]))
	}
}

func TestTheEditorPageSaysSavedTaskAndNothingAboutWhatRuns(t *testing.T) {
	h := taskSpecReplica(newTable(), "mia")
	putTaskSpec(h, "0", "name: Review\n")
	w := call(h, http.MethodGet, "/task-specs/review", nil)
	body := w.Body.String()
	for _, want := range []string{"Saved task", "name: Review", `name="base" value="1"`, "Not used yet", "/api/task-specs/review/check"} {
		if w.Code != 200 || !strings.Contains(body, want) {
			t.Fatalf("the editor lacks %q: %d %s", want, w.Code, body)
		}
	}
	if strings.Contains(body, "Repository spec") || strings.Contains(body, "task spec") || strings.Contains(body, "applies to tasks") {
		t.Fatalf("the editor says what it should not: %s", body)
	}
	if w := call(h, http.MethodGet, "/task-specs/never-saved", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `name="base" value="0"`) {
		t.Fatalf("a name never saved opens empty at version 0: %d", w.Code)
	}
}

func TestTheVersionsRouteDrawsOneVersionsDiffForABrowser(t *testing.T) {
	h := taskSpecReplica(newTable(), "mia")
	putTaskSpec(h, "0", "a: 1\n")
	req := httptest.NewRequest(http.MethodGet, taskSpecPath+"/versions?n=1", nil)
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "a: 1") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	req = httptest.NewRequest(http.MethodGet, taskSpecPath+"/versions?n=9", nil)
	req.Header.Set("HX-Request", "true")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("a version that is not there: %d", w.Code)
	}
}

// Two replicas rolled one at a time share the table. Whichever saves first wins and the other gets the winner's text.
func TestTwoReplicasSavingOnTheSameBaseKeepOneVersionInEitherOrder(t *testing.T) {
	for _, order := range [][2]string{{"old-first", "new-first"}, {"new-first", "old-first"}} {
		table := newTable()
		a, b := taskSpecReplica(table, "ann"), taskSpecReplica(table, "bo")
		first, second := a, b
		if order[0] == "new-first" {
			first, second = b, a
		}
		if w := putTaskSpec(first, "0", "a: first\n"); w.Code != 200 {
			t.Fatalf("%v first: %d %s", order, w.Code, w.Body)
		}
		w := putTaskSpec(second, "0", "a: second\n")
		if got := decodeTaskSpec(t, w); w.Code != http.StatusConflict || got.Text != "a: first\n" || got.Newest != 1 {
			t.Fatalf("%v second: %d %s", order, w.Code, w.Body)
		}
		if n := len(table.saved["tasks/review.yaml"]); n != 1 {
			t.Fatalf("%v kept %d versions", order, n)
		}
	}
}

// A replica without the routes, as the old build is beside the new one, answers a save with not found and writes
// nothing, so a person who retries lands on a replica that has them.
func TestAReplicaWithoutTheRoutesSavesNothing(t *testing.T) {
	table := newTable()
	old := chi.NewRouter()
	(&server{deps: Deps{}}).taskSpecRoutes(old)
	if w := putTaskSpec(old, "0", "a: 1\n"); w.Code != http.StatusNotFound || len(table.saved) != 0 {
		t.Fatalf("%d", w.Code)
	}
	if w := putTaskSpec(taskSpecReplica(table, "mia"), "0", "a: 1\n"); w.Code != 200 {
		t.Fatalf("the retry: %d %s", w.Code, w.Body)
	}
}

// A portal restart between a save and its answer leaves the person retrying the same request on a new process.
func TestARetryAfterARestartMakesNoSecondVersion(t *testing.T) {
	table := newTable()
	if w := putTaskSpec(taskSpecReplica(table, "mia"), "0", "a: 1\n"); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	restarted := taskSpecReplica(table, "mia")
	if w := putTaskSpec(restarted, "0", "a: 1\n"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatalf("the replay on the old base: %d %s", w.Code, w.Body)
	}
	if w := putTaskSpec(restarted, "1", "a: 1\n"); w.Code != 200 || !strings.Contains(w.Body.String(), `"unchanged":true`) {
		t.Fatalf("the replay on the new base: %d %s", w.Code, w.Body)
	}
	if n := len(table.saved["tasks/review.yaml"]); n != 1 {
		t.Fatalf("kept %d versions", n)
	}
}

func TestWhenTasksStartFromSavedTasksThePageAndTheToastSaySo(t *testing.T) {
	h := taskSpecReplicaOn(Config{TaskSpecsLive: true}, newTable(), "mia")
	req := httptest.NewRequest(http.MethodPut, taskSpecPath, strings.NewReader(url.Values{"base": {"0"}, "text": {"name: Review\n"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Saved v1. Tasks that start from now on use it.") {
		t.Fatalf("the toast: %d %s", w.Code, w.Body)
	}
	page := call(h, http.MethodGet, "/task-specs/review", nil).Body.String()
	if !strings.Contains(page, "Saving applies to tasks that start from now on.") || strings.Contains(page, "Not used yet") || strings.Contains(w.Body.String(), "Not used yet") {
		t.Fatalf("the page says what is not so: %s", page)
	}
}
