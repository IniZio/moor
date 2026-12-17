package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func inboxApp(t *testing.T) *app {
	return newApp(t, homeWithSpecs(t), func(c *config) { c.notifyEvery = time.Hour }).withRepos()
}

func setLevel(a *app, person, scope, level string) {
	a.t.Helper()
	a.do(req{method: http.MethodPut, path: "/api/notify/levels", person: person, form: url.Values{"scope": {scope}, "level": {level}, "label": {"x"}}}).has(a.t, http.StatusOK)
}

func inboxOf(a *app, person string) reply {
	return a.do(req{method: http.MethodGet, path: "/inbox", person: person})
}

func waiting(n int) string { return `id="n-waiting">` + strconv.Itoa(n) + "<" }

// inboxDetails is the detail of every waiting item, as the person opens each row in turn, so a test reads what each
// item shows and not only the one the page opens with.
func inboxDetails(a *app, person string) reply {
	a.t.Helper()
	page := inboxOf(a, person)
	var b strings.Builder
	for _, m := range regexp.MustCompile(`href="(/inbox\?item=[^"]+)"`).FindAllStringSubmatch(page.body, -1) {
		body := a.do(req{method: http.MethodGet, path: html.UnescapeString(m[1]), person: person}).body
		_, detail, _ := strings.Cut(body, `id="inbox-detail"`)
		detail, _, _ = strings.Cut(detail, `<section id="notes"`)
		b.WriteString(detail)
	}
	page.body = b.String()
	return page
}

func TestAnAskLandsInTheInboxOfTheOnesItReaches(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	runPageOf(a, id, "").has(t, http.StatusOK)
	a.do(req{method: http.MethodGet, path: "/tasks/" + id, person: "Ana"}).has(t, http.StatusOK)
	setLevel(a, "Ken", domain.RepoScope(shopWeb), "all")
	a.do(askReq(id, a.taskToken(id), "k1", "@Ana which greeting does the README use?")).has(t, http.StatusOK)

	inboxOf(a, "Mia").has(t, http.StatusOK, "@Ana which greeting does the README use?", "You started this task", "Needs you</dd>", waiting(1), `id="inbox-n">1<`, `value="howdy"`)
	inboxOf(a, "Ana").has(t, http.StatusOK, "The agent named you", waiting(1))
	ken := inboxOf(a, "Ken")
	ken.has(t, http.StatusOK, "You watch example-org/shop-web", waiting(1))
	ken.lacks(t, "The agent named you")
	zed := inboxOf(a, "Zed")
	zed.has(t, http.StatusOK, waiting(0))
	zed.lacks(t, `data-card`, `id="inbox-n">1<`)
	runPageOf(a, id, "").has(t, http.StatusOK, "to: Ana (named in it) · Ken (watching shop-web) · Mia (started it)")
}

func TestAWatchedSavedTaskReachesItsWatcherAndAnAskThatNamesYouKeepsItsReason(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	spec := fromSpec(seeded("61", 1, domain.Running, "Mia"), "PR evidence")
	a.seed(spec)
	setLevel(a, "Ken", domain.RepoScope(shopWeb), "all")
	setLevel(a, "Zed", domain.SpecScope("PR evidence"), "all")
	a.do(req{method: http.MethodGet, path: "/tasks/61", person: "Ana"}).has(t, http.StatusOK)
	a.do(askReq("61", a.taskToken("61"), "k1", "Does @Ana know?")).has(t, http.StatusOK)
	inboxOf(a, "Ken").has(t, http.StatusOK, "Does @Ana know?", "You watch example-org/shop-web")
	inboxOf(a, "Ana").has(t, http.StatusOK, "Does @Ana know?", "The agent named you")
	inboxOf(a, "Zed").has(t, http.StatusOK, "Does @Ana know?", "You watch PR evidence")
	runPageOf(a, "61", "").has(t, http.StatusOK, "to: Ana (named in it) · Ken (watching shop-web) · Zed (watching this saved task)")
	a.do(get("Zed", "/api/tasks?for=you")).has(t, http.StatusOK, `"why":"asks: Does @Ana know? · You watch PR evidence"`)
}

func TestTheLevelApiWatchesAndStopsWatchingAndRefusesIgnoreInPlainWords(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	put := func(scope, level string) reply {
		return a.do(req{method: http.MethodPut, path: "/api/notify/levels", person: "Ana", form: url.Values{"scope": {scope}, "level": {level}, "label": {"shop-web"}}})
	}
	scope := domain.RepoScope(shopWeb)
	put(scope, "all").has(t, http.StatusOK, "You watch shop-web")
	put(scope, "ignore").has(t, http.StatusBadRequest, "There is no ignore")
	put("nonsense", "all").has(t, http.StatusBadRequest)
	put(scope, "participating").has(t, http.StatusOK, "You no longer watch shop-web")
}

func TestAnEndedTaskShowsInTheInboxUntilItsStarterOpensItOrMarksItDone(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	done := seeded("51", 1, domain.Done, "Mia")
	done.EndedAt = time.Now().Add(-time.Minute)
	other := seeded("53", 3, domain.Failed, "Mia")
	other.EndedAt = time.Now().Add(-time.Minute)
	a.seed(done, seeded("52", 2, domain.Done, "Ken"), other)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(2))
	inboxDetails(a, "Mia").has(t, http.StatusOK, "Open result", "Open task", "Opening it moves this to Done", "You started this task")
	runPageOf(a, "51", "").has(t, http.StatusOK)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(1))
	a.do(req{method: http.MethodPost, path: "/inbox/tasks/53/done", person: "Mia", headers: map[string]string{"HX-Request": "true"}}).
		has(t, http.StatusOK, "Marked done. Moved to Done.", `id="inbox-n"`, `id="n-waiting" hx-swap-oob="true">0<`)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(0), `id="n-done">2<`)
	a.do(get("Mia", "/inbox?list=done")).has(t, http.StatusOK, "Done with this task", "Prompt of 51")
}

func endedAt(id string, n int, state domain.State, by string) domain.Task {
	t := seeded(id, n, state, by)
	t.EndedAt = time.Now().Add(-time.Minute)
	return t
}

// undoVals is the hx-vals of the toast's Undo button, as the browser would post it.
func undoVals(t *testing.T, body string) url.Values {
	t.Helper()
	m := regexp.MustCompile(`hx-post="/inbox/done/undo" hx-vals="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no Undo button in %s", body)
	}
	var vals map[string]string
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &vals); err != nil {
		t.Fatal(err)
	}
	return url.Values{"marked": {vals["marked"]}}
}

func TestMarkAllDoneMarksTheEndsTheListedPageHeldForThePersonAndLeavesTheRest(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	a.seed(endedAt("51", 1, domain.Done, "Mia"), endedAt("52", 2, domain.Failed, "Mia"), endedAt("54", 4, domain.Done, "Ken"))
	a.do(askReq(id, a.taskToken(id), "k1", "Hello or howdy?")).has(t, http.StatusOK)
	htmx := map[string]string{"HX-Request": "true"}

	page := inboxOf(a, "Mia")
	page.has(t, http.StatusOK, "Mark ended done", `hx-post="/inbox/done"`, waiting(3))
	inboxOf(a, "Zed").lacks(t, "Mark ended done")
	a.do(get("Mia", "/inbox?list=done")).lacks(t, "Mark ended done")
	a.seed(endedAt("55", 5, domain.Done, "Mia"))

	// The page listed 51 and 52, and Ken's 54 is posted too: only Mia's own, listed, waiting ends are marked.
	res := a.do(req{method: http.MethodPost, path: "/inbox/done", person: "Mia", headers: htmx, form: url.Values{"tasks": {"51,52,54"}}})
	res.has(t, http.StatusOK, "Marked 2 done. 1 still needs an answer.", "Undo", `id="n-waiting" hx-swap-oob="true">2<`, `id="n-done" hx-swap-oob="true">2<`, "Hello or howdy?")
	res.lacks(t, "Prompt of 51", "Prompt of 52")
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(2), "Hello or howdy?", "Prompt of 55")
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(1), "Prompt of 54")
	a.do(get("Mia", "/inbox?list=done")).has(t, http.StatusOK, "Done with this task", "Prompt of 51", "Prompt of 52")

	a.do(req{method: http.MethodPost, path: "/inbox/done", person: "Mia", headers: htmx, form: url.Values{"tasks": {"51,52"}}}).
		has(t, http.StatusOK, "Nothing to mark done.")

	back := a.do(req{method: http.MethodPost, path: "/inbox/done/undo", person: "Mia", headers: htmx, form: undoVals(t, res.body)})
	back.has(t, http.StatusOK, "Put back 2 in Waiting.", `id="n-waiting" hx-swap-oob="true">4<`)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(4), "Prompt of 51", "Prompt of 52")
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(1))
}

func TestUndoPutsBackOnlyTheEndsOfThePersonThatWereDone(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	a.seed(endedAt("51", 1, domain.Done, "Mia"), endedAt("54", 4, domain.Done, "Ken"))
	htmx := map[string]string{"HX-Request": "true"}
	a.do(get("Ken", "/tasks/54")).has(t, http.StatusOK)
	a.do(req{method: http.MethodPost, path: "/inbox/done/undo", person: "Mia", headers: htmx, form: url.Values{"marked": {"51,54@1"}}}).
		has(t, http.StatusOK, "Nothing to put back.")
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(1))
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(0))
}

func TestAnAnswerFromTheInboxClosesTheQuestionAndMovesItToDone(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	var ask struct{ ID int64 }
	made := a.do(askReq(id, a.taskToken(id), "k1", "Hello or howdy?"))
	made.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(made.body), &ask); err != nil {
		t.Fatal(err)
	}
	path := "/inbox/tasks/" + id + "/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	htmx := map[string]string{"HX-Request": "true"}
	empty := a.do(req{method: http.MethodPost, path: path, person: "Mia", headers: htmx, form: url.Values{"text": {"  "}}})
	empty.has(t, http.StatusUnprocessableEntity, "Pick an answer or write one.")
	if empty.header.Get("HX-Reswap") != "none" {
		t.Fatalf("a refusal swaps the card out: %v", empty.header)
	}
	a.do(req{method: http.MethodPost, path: path, person: "Mia", headers: htmx, form: url.Values{"pick": {"howdy"}, "text": {"typed"}}}).
		has(t, http.StatusOK, "Answered &#34;howdy&#34;", "Moved to Done.", `id="n-waiting" hx-swap-oob="true">0<`)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(0), `id="n-done">1<`)
	a.do(get("Mia", "/inbox?list=done")).has(t, http.StatusOK, "You answered &#34;howdy&#34;")
	a.do(req{method: http.MethodPost, path: path, person: "Mia", headers: htmx, form: url.Values{"pick": {"howdy"}}}).has(t, http.StatusConflict)
}

func TestTheForYouPageMovedToTheInbox(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	r := a.do(get("Mia", "/tasks?for=you"))
	if r.code != http.StatusFound || r.header.Get("Location") != "/inbox" {
		t.Fatalf("status %d to %q, want a redirect to /inbox", r.code, r.header.Get("Location"))
	}
}

func TestTheEndOfAPullRequestTaskShowsInTheInboxOfItsAuthorAndNoOneElse(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).withRepos().close()
	gh := githubtest.NewForTest(t)
	a, _ := ownSignInOn(t, dsn, gh)
	ana := githubtest.User{ID: 1003, Login: "Ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web"}}
	byAna, byZed := signedIn(t, a, gh, ana), signedIn(t, a, gh, zed)
	done := fromSpec(seeded("61", 1, domain.Done, ""), "pr-evidence")
	done.EndedAt = time.Now().Add(-time.Minute)
	done.Event.Context = json.RawMessage(`{"number":9,"pull_request":{"number":9,"user":{"login":"ana"}}}`)
	a.seed(done)
	a.do(as(byAna, get("", "/inbox"))).has(t, http.StatusOK, "You wrote its pull request", waiting(1))
	a.do(as(byZed, get("", "/inbox"))).has(t, http.StatusOK, waiting(0))
}

func TestTheNotifierPushesEachAskToTheBrowsersOfTheOnesItReachesOnce(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	got := map[string]int{}
	push := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path]++
		mu.Unlock()
		if r.Header.Get("Authorization") == "" || r.Header.Get("TTL") == "" || r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("push request %v lacks its VAPID, TTL or encoding", r.Header)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(push.Close)
	a := inboxApp(t)
	cfg := config{listen: "127.0.0.1:0", database: a.dsn, userHeader: userHeader, orgName: "example-org", secretKey: a.key, notifyEvery: time.Hour, pushClient: push.Client()}
	p, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	a.do(get("Mia", "/api/push/key")).has(t, http.StatusOK, `"key":"B`)
	for _, who := range []string{"mia", "ken", "zed"} {
		priv, _ := ecdh.P256().GenerateKey(rand.Reader)
		auth := make([]byte, 16)
		_, _ = rand.Read(auth)
		sub, _ := json.Marshal(map[string]any{"endpoint": push.URL + "/" + who, "keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(auth),
		}})
		a.do(req{method: http.MethodPost, path: "/api/push/subscription", person: strings.ToUpper(who[:1]) + who[1:], json: true, body: string(sub)}).has(t, http.StatusNoContent)
	}
	id := runningPlain(t, a, "")
	setLevel(a, "Ken", domain.RepoScope(shopWeb), "all")
	a.do(askReq(id, a.taskToken(id), "k1", "Which greeting?")).has(t, http.StatusOK)
	for range 2 {
		if err := p.notifier.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got["/mia"] != 1 || got["/ken"] != 1 || got["/zed"] != 0 {
		t.Fatalf("pushes %v, want one each to Mia and Ken and none to Zed", got)
	}
}

func putWatch(a *app, person, scope, level, view string) reply {
	a.t.Helper()
	form := url.Values{"scope": {scope}, "level": {level}, "label": {"example-org/shop-web"}, "view": {view}}
	return a.do(req{method: http.MethodPut, path: "/api/notify/levels", person: person, form: form, headers: map[string]string{"HX-Request": "true"}})
}

func TestAWatchersCardNamesTheWatchStopsItInPlaceAndTheWatchingPageListsIt(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	scope := domain.RepoScope(shopWeb)
	putWatch(a, "Ken", scope, "all", "").has(t, http.StatusOK, "You watch example-org/shop-web")
	a.do(askReq(id, a.taskToken(id), "k1", "Which greeting?")).has(t, http.StatusOK)
	ken := inboxOf(a, "Ken")
	ken.has(t, http.StatusOK, "You watch example-org/shop-web", "Stop watching example-org/shop-web", `href="/inbox/watching">Watching 1<`, waiting(1))
	a.do(get("Ken", "/inbox/watching")).has(t, http.StatusOK, "Stop watching", "example-org/shop-web", "Repository")
	stop := putWatch(a, "Ken", scope, "participating", "")
	stop.has(t, http.StatusOK, "You no longer watch example-org/shop-web")
	if got := stop.header.Get("HX-Trigger"); got != "watches" {
		t.Errorf("stopping told the page %q, want watches so it reads itself again", got)
	}
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(0), `href="/inbox/watching">Watching 0<`)
	a.do(get("Ken", "/inbox/watching")).has(t, http.StatusOK, "You watch nothing.")
	inboxOf(a, "Mia").has(t, http.StatusOK, "You started this task")
}

func TestTheTaskMenuWatchesTheRepositoryAndTurnsIntoStopWatching(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	scope := domain.RepoScope(shopWeb)
	a.do(get("Ken", "/tasks/"+id)).has(t, http.StatusOK, ">Watch example-org/shop-web<")
	putWatch(a, "Ken", scope, "all", "menu").has(t, http.StatusOK, ">Stop watching example-org/shop-web<", "You watch example-org/shop-web")
	a.do(get("Ken", "/tasks/"+id)).has(t, http.StatusOK, ">Stop watching example-org/shop-web<")
	putWatch(a, "Ken", scope, "participating", "menu").has(t, http.StatusOK, ">Watch example-org/shop-web<")
}

func inboxDecide(a *app, task domain.TaskID, bid int64, action string, all bool) reply {
	a.t.Helper()
	form := url.Values{"action": {action}}
	if all {
		form.Set("all", "1")
	}
	path := "/inbox/tasks/" + string(task) + "/blocked/" + strconv.FormatInt(bid, 10)
	return a.do(req{method: http.MethodPost, path: path, person: "Mia", form: form, headers: map[string]string{"HX-Request": "true"}})
}

func oobWaiting(n int) string {
	return "id=\"n-waiting\" hx-swap-oob=\"true\">" + strconv.Itoa(n) + "<"
}

func TestARunningTasksRefusedHostsAreOneInboxCardWithARowEachForTheStarterAndWatchers(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	a.report(tk, "41", askedReport)
	putWatch(a, "Ken", domain.RepoScope(shopWeb), "all", "").has(t, http.StatusOK)
	mia := inboxOf(a, "Mia")
	mia.has(t, http.StatusOK, "Blocked request", ">api.example.com<", "DELETE /items/1", ">fonts.example.com<", "GET /css", "You started this task",
		">Allow for this task<", ">Allow for shop-web<", ">Dismiss all<", ">Allow all for shop-web<", waiting(1))
	mia.lacks(t, "Stop watching", " needs ")
	inboxOf(a, "Ken").has(t, http.StatusOK, ">fonts.example.com<", "You watch example-org/shop-web", "Stop watching example-org/shop-web", waiting(1))
	inboxOf(a, "Ana").has(t, http.StatusOK, waiting(0))

	ids := a.blockedIDs("41")
	left := inboxDecide(a, "41", ids[0], "allow_repo", false)
	left.has(t, http.StatusOK, "Allowed for the repository.", oobWaiting(1), "data-card", ">api.example.com<")
	left.lacks(t, ">fonts.example.com<")
	gone := inboxDecide(a, "41", ids[1], "allow_task", false)
	gone.has(t, http.StatusOK, "Allowed for this task.", oobWaiting(0))
	gone.lacks(t, "data-card")
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(0))
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(0))
}

func (a *app) blockedIDs(task domain.TaskID) []int64 {
	a.t.Helper()
	var snap blockedSnap
	if err := json.Unmarshal([]byte(a.do(get("Mia", "/api/tasks/"+string(task))).body), &snap); err != nil {
		a.t.Fatalf("snapshot of %s: %v", task, err)
	}
	ids := make([]int64, len(snap.Blocked))
	for i, b := range snap.Blocked {
		ids[i] = b.ID
	}
	return ids
}

func (a *app) sweepRun(id domain.TaskID, v int) {
	run := fromSpec(seeded(string(id), 10, domain.Running, "Mia"), "cve-sweep")
	run.SpecVersion = v
	a.seed(run)
}

func TestOneAllowFromTheInboxSettlesAHostRefusedInEveryRunOfASavedTask(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.sweepTask("51", advisorySpec)
	ids := []domain.TaskID{"51", "52", "53", "54", "55", "56"}
	for i, id := range ids {
		if i > 0 {
			a.sweepRun(id, 1)
		}
		a.report(tk, id, fontsReport)
	}
	a.report(tk, "41", fontsReport)
	putWatch(a, "Mia", domain.SpecScope("cve-sweep"), "all", "").has(t, http.StatusOK)
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(2))
	mia := inboxDetails(a, "Mia")
	mia.has(t, http.StatusOK, "cve-sweep needs 1 host", "6 tasks", ">Allow all for cve-sweep<")
	if n := strings.Count(mia.body, ">fonts.example.com<"); n != 2 {
		t.Fatalf("the Inbox lists fonts.example.com %d times, want once for the saved task and once for task 41", n)
	}
	mia.lacks(t, ">Allow for this task<")

	res := inboxDecide(a, "56", a.blockedIDs("53")[0], "allow_task_spec", true)
	res.has(t, http.StatusOK, "Allowed for the saved task.", oobWaiting(1), "Allowed for the saved task</span>", `data-item="blocked-41"`)
	res.lacks(t, "cve-sweep needs")
	v, err := a.store().LatestTaskSpec(context.Background(), sweepFile)
	if err != nil || v.N != 2 || strings.Count(v.Text, "fonts.example.com") != 1 {
		t.Fatalf("%s v%d (%v), want one more version with the host once:\n%s", sweepFile, v.N, err, v.Text)
	}
	after := inboxOf(a, "Mia")
	after.has(t, http.StatusOK, waiting(1))
	after.lacks(t, "cve-sweep needs")
	for _, id := range ids {
		a.do(get("Mia", "/tasks/"+string(id))).has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed for this saved task")
	}
	a.sweepRun("57", 2)
	for _, id := range append(ids, "57") {
		if _, ok := hostRule(a.boxPolicy(tk, id), "fonts.example.com"); !ok {
			t.Errorf("task %s, 57 started after the Allow, is refused fonts.example.com, which would ask again", id)
		}
	}
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(1))
}

const cdnReport = "{\"task\":\"41\",\"host\":\"cdn.example.com\",\"port\":443,\"method\":\"GET\",\"path\":\"/lib.js\",\"entry\":\"GET /lib.js\",\"reason\":\"host_not_allowed\"}"

func TestAllowAllForTheRepositorySavesEveryListedHostInOneVersion(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	a.report(tk, "41", cdnReport)
	inboxOf(a, "Mia").has(t, http.StatusOK, ">fonts.example.com<", ">cdn.example.com<", waiting(1))
	res := inboxDecide(a, "41", a.blockedIDs("41")[0], "allow_repo", true)
	res.has(t, http.StatusOK, "Allowed for the repository.", oobWaiting(0))
	res.lacks(t, "data-card")
	spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb)
	if err != nil || spec.N != 1 || !strings.Contains(spec.Text, "fonts.example.com") || !strings.Contains(spec.Text, "cdn.example.com") {
		t.Fatalf("repo spec v%d (%v), want one version with both hosts:\n%s", spec.N, err, spec.Text)
	}
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "Blocked requests, all allowed")
}

func TestMarkAllDoneLeavesABlockedRequestAndAWatchedQuestionAsStillNeedingAnAnswer(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	putWatch(a, "Ken", domain.RepoScope(shopWeb), "all", "").has(t, http.StatusOK)
	id := runningPlain(t, a, "")
	a.do(askReq(id, a.taskToken(id), "k1", "Hello or howdy?")).has(t, http.StatusOK)
	a.seed(endedAt("54", 4, domain.Done, "Ken"))
	htmx := map[string]string{"HX-Request": "true"}
	inboxOf(a, "Ken").has(t, http.StatusOK, "Mark ended done", "GET fonts.example.com/css", "Hello or howdy?", "Prompt of 54", waiting(3))

	res := a.do(req{method: http.MethodPost, path: "/inbox/done", person: "Ken", headers: htmx, form: url.Values{"tasks": {"54,41," + id}}})
	res.has(t, http.StatusOK, "Marked 1 done. 2 still need an answer.", "Undo", `id="n-waiting" hx-swap-oob="true">2<`, "GET fonts.example.com/css", "Hello or howdy?")
	res.lacks(t, "Prompt of 54")
	ken := inboxOf(a, "Ken")
	ken.has(t, http.StatusOK, waiting(2), "GET fonts.example.com/css", "Hello or howdy?")
	ken.lacks(t, "Mark ended done")

	back := a.do(req{method: http.MethodPost, path: "/inbox/done/undo", person: "Ken", headers: htmx, form: undoVals(t, res.body)})
	back.has(t, http.StatusOK, "Put back 1 in Waiting.", `id="n-waiting" hx-swap-oob="true">3<`, "GET fonts.example.com/css")
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(3), "Prompt of 54")
}

const raisedReport = "# Checkout\n\n## Cart\n\n| Case | Steps | Result |\n|---|---|---|\n" +
	"| `cart-total` | Open the cart | Pass |\n" +
	"| `cart-badge` | Add two items | Looks off<br>the badge covers the price |\n" +
	"| `cart-pay` | Pay with a card | Blocked<br>needs a test card |\n" +
	"| `cart-undo` | Remove an item | Looks off |\n\n## cart-pay\n\nA test card would unblock it.\n"

// endedWith has Mia's task publish a markdown report and then end.
func endedWith(t *testing.T, a *app, report string) string {
	t.Helper()
	id := runningPlain(t, a, "")
	a.do(markdownReq(id, a.taskToken(id), "k1", "", report)).has(t, http.StatusOK)
	_, db := a.tasks()
	task, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	task.State, task.EndedAt = domain.Done, time.Now().Add(-time.Minute)
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: task}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAnEndedTasksRowCountsTheRowsOfItsReportThatNeedAPersonAndItsDetailListsThem(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := endedWith(t, a, raisedReport)
	list := inboxOf(a, "Mia")
	list.has(t, http.StatusOK, "2 Looks off · 1 Blocked")
	if strings.Contains(list.body, "Done: Result page") {
		t.Errorf("the row still reads Done: Result page: %s", list.body)
	}
	detail := inboxDetails(a, "Mia")
	detail.has(t, http.StatusOK, "cart-badge", "the badge covers the price", "cart-undo", "cart-pay", "needs a test card",
		`href="/results/`+id+`/1#cart-pay"`)
	if strings.Contains(detail.body, "cart-total") {
		t.Errorf("a passing row is listed: %s", detail.body)
	}
}

func TestAnEndedTaskWhoseReportHasNoRowToLookAtKeepsItsResultPageLine(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	endedWith(t, a, "# Checkout\n\n| Case | Result |\n|---|---|\n| cart-total | Pass |\n")
	inboxOf(a, "Mia").has(t, http.StatusOK, "Done: ")
}
