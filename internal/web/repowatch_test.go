package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	shopWebRepo  = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	shopAPIRepo  = domain.Repo{Host: "github.com", Path: "example-org/shop-api"}
	shopDocsRepo = domain.Repo{Host: "github.com", Path: "example-org/shop-docs"}
)

// watchStore keeps watches in memory, as the store does: SetWatch adds or drops one and Watches reads them all.
type watchStore struct {
	Notify
	watches map[domain.Person]domain.Watches
}

func (w *watchStore) Watches(context.Context) (map[domain.Person]domain.Watches, error) {
	return w.watches, nil
}

func (w *watchStore) SetWatch(_ context.Context, p domain.Person, scope string, on bool) error {
	if w.watches[p] == nil {
		w.watches[p] = domain.Watches{}
	}
	if on {
		w.watches[p][scope] = true
	} else {
		delete(w.watches[p], scope)
	}
	return nil
}

func (*watchStore) KnownPeople(context.Context) ([]domain.Person, error) { return nil, nil }

// listedRepos lists the repositories as the App and the home hold them.
type listedRepos []domain.RepositoryInfo

func (l listedRepos) Repositories(context.Context) ([]domain.RepositoryInfo, error) { return l, nil }

func (l listedRepos) Repository(context.Context, domain.Repo) (domain.RepositoryInfo, error) {
	return domain.RepositoryInfo{}, domain.ErrNotFound
}

func (listedRepos) BuildNow(context.Context, domain.Repo, domain.Person) (domain.BuildQueued, error) {
	return domain.BuildQueued{}, nil
}

type taskCountsOf struct {
	linkTasks
	counts []domain.RepoTaskCount
}

func (c taskCountsOf) TaskCounts(context.Context, domain.Sight) ([]domain.RepoTaskCount, error) {
	return c.counts, nil
}

// watchDeps has three repositories: shop-web, which a schedule starts runs on, shop-api and shop-docs, which nothing starts
// by itself. Mia, who is signed in, and Ken watch shop-docs; nobody watches the other two.
func watchDeps() (Deps, *watchStore) {
	deps := savedTaskDeps(dependencySpec)
	store := &watchStore{watches: map[domain.Person]domain.Watches{
		"Mia": {domain.RepoScope(shopDocsRepo): true},
		"Ken": {domain.RepoScope(shopDocsRepo): true},
	}}
	deps.Notify = store
	deps.Repositories = listedRepos{{Repo: shopWebRepo, HasFolder: true}, {Repo: shopAPIRepo, HasFolder: true}, {Repo: shopDocsRepo, HasFolder: true}}
	deps.Tasks = taskCountsOf{counts: []domain.RepoTaskCount{{Repo: shopWebRepo, Total: 3}, {Repo: shopAPIRepo, Total: 1}}}
	return deps, store
}

// trOf is the markup of the table row that names name.
func trOf(t *testing.T, body, name string) string {
	t.Helper()
	at := strings.Index(body, `title="`+name+`"`)
	if at < 0 {
		t.Fatalf("no row for %s", name)
	}
	start := strings.LastIndex(body[:at], "<tr")
	return body[start : at+strings.Index(body[at:], "</tr>")]
}

func TestTheRepositoriesPageListsEachRepositoryWithItsTasksAndWhoWatchesIt(t *testing.T) {
	deps, _ := watchDeps()
	code, body := pageAt(t, deps, "/repos")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, ">Repositories</h1>", "3 repositories · 1 nobody watches", "Watched by", `href="/repositories"`)
	docs := trOf(t, body, "example-org/shop-docs")
	hasAll(t, docs, ">0 tasks<", ">You, Ken<", `aria-label="Watch example-org/shop-docs"`, "checked", `href="/repositories/github.com/example-org/shop-docs/spec"`)
	web := trOf(t, body, "example-org/shop-web")
	hasAll(t, web, ">3 tasks<", `mo-sv-paused`, "Nobody")
	if strings.Contains(web, "checked") {
		t.Errorf("Mia does not watch shop-web but its switch is on")
	}
	if api := trOf(t, body, "example-org/shop-api"); strings.Contains(api, "mo-sv-paused") || !strings.Contains(api, ">1 task<") || !strings.Contains(api, ">Nobody<") {
		t.Errorf("a repository nothing starts runs on by itself says Nobody plainly, with its one task:\n%s", api)
	}
	if strings.Contains(body, "also get every question") {
		t.Errorf("the page explains watching in a paragraph")
	}
}

func TestARepositoryTasksRanOnButTheAppNoLongerReachesHasNoSettingsLink(t *testing.T) {
	deps, _ := watchDeps()
	gone := domain.Repo{Host: "github.com", Path: "example-org/old-site"}
	deps.Tasks = taskCountsOf{counts: []domain.RepoTaskCount{{Repo: gone, Total: 2}}}
	_, body := pageAt(t, deps, "/repos")
	row := trOf(t, body, "example-org/old-site")
	if strings.Contains(row, "/spec") || !strings.Contains(row, ">2 tasks<") {
		t.Errorf("a repository tasks ran on is listed with its tasks and no link to settings it lacks:\n%s", row)
	}
}

func TestFlippingASwitchSendsTheLevelRouteAndTheRowSaysYouAfterwards(t *testing.T) {
	deps, store := watchDeps()
	_, before := pageAt(t, deps, "/repos")
	web := trOf(t, before, "example-org/shop-web")
	hasAll(t, web, `hx-put="/api/notify/levels"`, "&#34;level&#34;:&#34;all&#34;", "&#34;scope&#34;:&#34;repo:github.com/example-org/shop-web&#34;")

	deps.Machines = noMachines{}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"level": {"all"}, "scope": {domain.RepoScope(shopWebRepo)}, "label": {"example-org/shop-web"}}
	req := httptest.NewRequest(http.MethodPut, "/api/notify/levels", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User", "Mia")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Trigger") != "watches" || !store.watches["Mia"][domain.RepoScope(shopWebRepo)] {
		t.Fatalf("the level route answered %d with %q, watches %v", rec.Code, rec.Header().Get("HX-Trigger"), store.watches)
	}
	_, after := pageAt(t, deps, "/repos")
	web = trOf(t, after, "example-org/shop-web")
	hasAll(t, web, ">You<", "checked", "&#34;level&#34;:&#34;participating&#34;")
	if strings.Contains(web, "mo-sv-paused") {
		t.Errorf("shop-web still says Nobody once Mia watches it")
	}
	if strings.Contains(after, "nobody watches") {
		t.Errorf("the lead still counts a repository nobody watches")
	}
}

func TestTheOldWatchingPageRedirectsToRepositories(t *testing.T) {
	deps, _ := watchDeps()
	deps.Machines = noMachines{}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/inbox/watching", nil)
	req.Header.Set("X-User", "Mia")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/repos" {
		t.Errorf("/inbox/watching answered %d to %q, want a permanent redirect to /repos", rec.Code, rec.Header().Get("Location"))
	}
}

func TestTheRailReadsInboxTasksBoxesRepositoriesSavedTasksAndAPhoneBarKeepsAllFive(t *testing.T) {
	deps, _ := watchDeps()
	_, body := pageAt(t, deps, "/repos")
	at := []int{}
	for _, href := range []string{"/inbox", "/tasks", "/boxes", "/repos", "/task-specs"} {
		at = append(at, strings.Index(body, `<a class="os-sidebar-link" href="`+href+`"`))
	}
	if at[0] < 0 || !sort.IntsAreSorted(at) {
		t.Errorf("the rail should read Inbox, Tasks, Boxes, Repositories, Saved tasks; their places are %v", at)
	}
	if strings.Contains(body, "mo-wide-only") {
		t.Errorf("a rail destination is kept out of a phone's bottom bar, which carries five tabs and Settings")
	}
	if !strings.Contains(body, `href="/repos" aria-current="page"`) {
		t.Errorf("the rail does not mark Repositories as the current page")
	}
}

func TestSettingsRepositoriesAndTheRepositoriesPageLinkToEachOther(t *testing.T) {
	hasAll(t, linkTo(t, renderText(t, reposActions()), "/repos"), ">Watching<")
	hasAll(t, linkTo(t, renderText(t, repoWatchActions()), "/repositories"), ">Settings<")
}

func TestTheSavedTasksListNamesWhoWatchesEachSavedTaskWithASwitch(t *testing.T) {
	deps, store := watchDeps()
	deps.Specs = homeSpecs{[]domain.SpecFile{dependencySpec, evidenceSpec}}
	store.watches["Mia"][domain.SpecScope("Dependency check")] = true
	store.watches["Ken"][domain.SpecScope("Dependency check")] = true
	_, body := pageAt(t, deps, "/task-specs")
	hasAll(t, body, ">Watched by</th>")
	dep := trOf(t, body, "Dependency check")
	hasAll(t, dep, ">You, Ken<", `aria-label="Watch Dependency check"`, "checked", `aria-label="Run Dependency check"`)
	ev := trOf(t, body, "PR evidence")
	hasAll(t, ev, "mo-sv-paused", "Nobody", `aria-label="Watch PR evidence"`, `aria-label="Run PR evidence"`)
	if strings.Contains(ev, "checked") {
		t.Errorf("Mia does not watch PR evidence but its switch is on")
	}
}

func TestASavedTaskNoPersonStartsIsNotWarnedAbout(t *testing.T) {
	deps, _ := watchDeps()
	byHand := domain.SpecFile{File: "tasks/audit.yaml", Spec: domain.TaskSpec{Name: "Audit", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "Audit."}}
	deps.Specs = homeSpecs{[]domain.SpecFile{byHand}}
	_, body := pageAt(t, deps, "/task-specs")
	if row := trOf(t, body, "Audit"); strings.Contains(row, "mo-sv-paused") || !strings.Contains(row, ">Nobody<") {
		t.Errorf("a saved task only a person starts says Nobody without the warning:\n%s", row)
	}
}
