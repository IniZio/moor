package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	miaByProxy      = "mia@example.com,1001"
	miaByProxyShown = "mia@example.com"
)

var zed = githubtest.User{ID: 1002, Login: "zed", Name: "Zed Example", Repositories: []string{"example-org/shop-web"}}

// ownSignInOn is a portal on dsn whose people sign in through gh, with Mia as its owner. It gives Mia's person key.
func ownSignInOn(t *testing.T, dsn string, gh *githubtest.Fake) (*app, domain.Person) {
	t.Helper()
	u, err := url.Parse(gh.URL())
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.ForgeAccount{Host: u.Host, ID: "1001"}.Key()
	a := newAppOn(t, dsn, func(c *config) {
		c.signIn = signInConfig{mode: signInGitHub, owner: owner, github: github.IdentityConfig{
			ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
		}}
		if err := c.signIn.check(); err != nil {
			t.Fatal(err)
		}
	})
	return a, owner
}

func as(b *browser, r req) req {
	r.person = ""
	h := map[string]string{"Cookie": "__Host-moor_session=" + b.cookies["__Host-moor_session"].Value}
	for k, v := range r.headers {
		h[k] = v
	}
	r.headers = h
	return r
}

func signedIn(t *testing.T, a *app, gh *githubtest.Fake, u githubtest.User) *browser {
	t.Helper()
	gh.SignInAs(u)
	b := newBrowser(t, a)
	if w := b.signIn("/"); w.Code != http.StatusFound {
		t.Fatalf("sign-in as %s: %d %s", u.Login, w.Code, w.Body.String())
	}
	return b
}

func storedPeople(t *testing.T, dsn string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, `SELECT 'tasks.started_by=' || started_by FROM tasks
		UNION ALL SELECT 'tasks.token_owner=' || token_owner FROM tasks WHERE token_owner <> ''
		UNION ALL SELECT 'machines.enrolled_by=' || enrolled_by FROM machines
		UNION ALL SELECT 'settings_documents.saved_by=' || saved_by FROM settings_documents`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// headerEra fills dsn as a portal behind the sign-in proxy leaves it: settings Mia saved, a prompt she typed, one
// automation typed as agent, an event's task and a machine she enrolled.
func headerEra(t *testing.T, dsn string) (machine string) {
	t.Helper()
	h := newAppOn(t, dsn, withPublicURL).withRepos()
	h.do(startJSON(miaByProxy, "example-org/shop-web", "typed before the cutover")).has(t, http.StatusCreated)
	h.do(startJSON("agent", "example-org/shop-web", "typed by automation")).has(t, http.StatusCreated)
	h.seed(seeded("90", 1, domain.Done, string(domain.EventPerson("github"))))
	machine, _ = h.addMachine(miaByProxy)
	h.close()
	return machine
}

func TestOldPeopleMoveToPersonKeysOnceWhenOwnSignInStarts(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	headerEra(t, dsn)
	gh := githubtest.NewForTest(t)
	a, owner := ownSignInOn(t, dsn, gh)
	want := []string{
		"machines.enrolled_by=" + string(owner),
		"settings_documents.saved_by=" + string(owner),
		"tasks.started_by=" + string(owner),
		"tasks.started_by=event:github",
		"tasks.started_by=service:agent",
	}
	if got := storedPeople(t, dsn); !slices.Equal(got, want) {
		t.Fatalf("after the cutover\n got %q\nwant %q", got, want)
	}
	a.close()
	ownSignInOn(t, dsn, gh)
	if got := storedPeople(t, dsn); !slices.Equal(got, want) {
		t.Fatalf("a second start changed people\n got %q\nwant %q", got, want)
	}
}

func TestOwnSignInWithOldPeopleAndNoOwnerRefusesToStart(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	headerEra(t, dsn)
	gh := githubtest.NewForTest(t)
	cfg := config{listen: "127.0.0.1:0", database: dsn, orgName: "example-org", secretKey: testKey(t), signIn: signInConfig{
		mode: signInGitHub, github: github.IdentityConfig{ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL()},
	}}
	if err := cfg.signIn.check(); err != nil {
		t.Fatal(err)
	}
	before := storedPeople(t, dsn)
	if _, closeApp, err := build(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "PORTAL_OWNER_PERSON") {
		if closeApp != nil {
			closeApp()
		}
		t.Fatalf("build without an owner: %v", err)
	}
	if got := storedPeople(t, dsn); !slices.Equal(got, before) {
		t.Fatalf("a refused cutover changed people\n got %q\nwant %q", got, before)
	}
}

func TestHeaderSignInRewritesNoPerson(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	headerEra(t, dsn)
	before := storedPeople(t, dsn)
	h := newAppOn(t, dsn)
	if got := storedPeople(t, dsn); !slices.Equal(got, before) {
		t.Fatalf("header sign-in changed people\n got %q\nwant %q", got, before)
	}
	h.do(get("Ken", "/tasks")).has(t, http.StatusOK, `mo-task-who">`+miaByProxyShown+`</span>`, `mo-task-who">agent</span>`)
}

func TestATaskStartedAfterSignInShowsTheLoginOnTheRowTheRunPageAndTheAPI(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).withRepos().close()
	gh := githubtest.NewForTest(t)
	a, owner := ownSignInOn(t, dsn, gh)
	b := signedIn(t, a, gh, mia)
	r := a.do(as(b, startJSON("", "example-org/shop-web", "Add a coupon field")))
	r.has(t, http.StatusCreated, `"started_by":"`+string(owner)+`"`, `"started_by_login":"mia"`)
	var out struct {
		Task struct{ ID string } `json:"task"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	list := a.do(as(b, get("", "/tasks")))
	list.has(t, http.StatusOK, `mo-task-who">mia</span>`)
	list.lacks(t, `mo-task-who">`+string(owner)+`</span>`, ">"+string(owner)+"<")
	run := a.do(as(b, get("", "/tasks/"+out.Task.ID)))
	run.has(t, http.StatusOK, "<dd>mia · ")
	run.lacks(t, string(owner))
	a.do(as(b, get("", "/api/tasks"))).has(t, http.StatusOK, `"started_by_login":"mia"`)
	a.do(as(b, get("", "/api/tasks/"+out.Task.ID))).has(t, http.StatusOK, `"started_by_login":"mia"`)
}

func TestSettingsHistoryShowsTheLoginOfEachSaver(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).withRepos().close()
	gh := githubtest.NewForTest(t)
	a, owner := ownSignInOn(t, dsn, gh)
	b := signedIn(t, a, gh, zed)
	var cur struct {
		Version int    `json:"version"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal([]byte(a.do(as(b, get("", "/api/settings"))).body), &cur); err != nil {
		t.Fatal(err)
	}
	a.do(as(b, put("", cur.Version, cur.Text+"# zed was here\n"))).has(t, http.StatusOK)
	signedIn(t, a, gh, mia)
	versions := a.do(as(b, get("", "/api/settings/versions")))
	versions.has(t, http.StatusOK, `"saved_by_login":"zed"`, `"saved_by_login":"mia"`, `"saved_by":"`+string(owner)+`"`)
	history := a.do(as(b, hx(get("", "/api/settings/versions"))))
	history.has(t, http.StatusOK, "zed", "mia")
	history.lacks(t, string(owner))
	a.do(as(b, get("", "/settings?version=1"))).has(t, http.StatusOK, "saved by mia")
}

func TestTheOwnersMachineStaysTheirsAfterTheCutoverAndNoOneElses(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	id := headerEra(t, dsn)
	gh := githubtest.NewForTest(t)
	a, _ := ownSignInOn(t, dsn, gh)
	mine := signedIn(t, a, gh, mia)
	theirs := signedIn(t, a, gh, zed)
	a.do(as(mine, get("", "/api/machines"))).has(t, http.StatusOK, `"enrolled_by_login":"mia"`, `"controls":true`)
	a.do(as(theirs, get("", "/api/machines"))).has(t, http.StatusOK, `"enrolled_by_login":"mia"`, `"controls":false`)
	a.do(as(mine, get("", "/api/machines/"+id+"/ask?verb=remove"))).has(t, http.StatusOK)
	a.do(as(theirs, get("", "/api/machines/"+id+"/ask?verb=remove"))).has(t, http.StatusForbidden)
	page := a.do(as(theirs, get("", "/machines")))
	page.has(t, http.StatusOK, "Enrolled by mia")
	page.lacks(t, miaByProxy)
}

func testKey(t *testing.T) []byte {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(testKeyB64)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
