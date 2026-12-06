package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func forYou(a *app, person string) reply {
	return a.do(req{method: http.MethodGet, path: "/tasks?for=you", person: person})
}

func TestAnAskLandsInTheForYouOfTheOnesItReaches(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := runningPlain(t, a, "")
	runPageOf(a, id, "").has(t, http.StatusOK)
	a.do(req{method: http.MethodGet, path: "/tasks/" + id, person: "Ana"}).has(t, http.StatusOK)
	setLevel(a, "Ken", domain.RepoScope(shopWeb), "all")
	setLevel(a, "Zed", domain.RepoScope(shopWeb), "ignore")
	a.do(askReq(id, a.taskToken(id), "k1", "@Ana which greeting does the README use?")).has(t, http.StatusOK)

	forYou(a, "Mia").has(t, http.StatusOK, "asks you: @Ana which greeting does the README use?", `id="n-you">1<`, `id="n-all">1<`)
	forYou(a, "Ana").has(t, http.StatusOK, "asks you: @Ana which greeting", `id="n-you">1<`)
	ken := forYou(a, "Ken")
	ken.has(t, http.StatusOK, "asks: @Ana which greeting", `id="n-you">0<`)
	ken.lacks(t, "asks you:")
	forYou(a, "Zed").has(t, http.StatusOK, "Nothing for you.", `id="n-you">0<`)
	runPageOf(a, id, "").has(t, http.StatusOK, "to: Ana (named in it) · Ken (watching shop-web) · Mia (started it)")
}

func TestASpecLevelBeatsTheRepositoryLevelAndIgnoreKeepsAnAskThatNamesYou(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	spec := fromSpec(seeded("61", 1, domain.Running, "Mia"), "PR evidence")
	a.seed(spec)
	setLevel(a, "Ken", domain.RepoScope(shopWeb), "all")
	setLevel(a, "Ken", domain.SpecScope("PR evidence"), "ignore")
	setLevel(a, "Ana", domain.SpecScope("PR evidence"), "ignore")
	setLevel(a, "Zed", domain.SpecScope("PR evidence"), "all")
	a.do(askReq("61", a.taskToken("61"), "k1", "Does @Ana know?")).has(t, http.StatusOK)
	forYou(a, "Ken").has(t, http.StatusOK, "Nothing for you.")
	forYou(a, "Ana").has(t, http.StatusOK, "asks you: Does @Ana know?")
	forYou(a, "Zed").has(t, http.StatusOK, "asks: Does @Ana know?", `id="n-you">0<`)
	runPageOf(a, "61", "").has(t, http.StatusOK, "to: Ana (named in it) · Zed (watching this saved task)")
	a.do(req{method: http.MethodPut, path: "/api/notify/levels", person: "Ana", form: url.Values{"scope": {"nonsense"}, "level": {"all"}}}).has(t, http.StatusBadRequest)
}

func TestAnEndedTaskShowsInForYouUntilItsStarterOpensIt(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	done := seeded("51", 1, domain.Done, "Mia")
	done.EndedAt = done.CreatedAt.Add(time.Minute)
	a.seed(done, seeded("52", 2, domain.Done, "Ken"))
	forYou(a, "Mia").has(t, http.StatusOK, "ended, not opened since", `id="n-you">1<`)
	runPageOf(a, "51", "").has(t, http.StatusOK)
	forYou(a, "Mia").has(t, http.StatusOK, "Nothing for you.", `id="n-you">0<`)
}

func TestTheEndOfAPullRequestTaskShowsInForYouOfItsAuthorAndNoOneElse(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).withRepos().close()
	gh := githubtest.NewForTest(t)
	a, _ := ownSignInOn(t, dsn, gh)
	ana := githubtest.User{ID: 1003, Login: "Ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web"}}
	byAna, byZed := signedIn(t, a, gh, ana), signedIn(t, a, gh, zed)
	done := fromSpec(seeded("61", 1, domain.Done, ""), "pr-evidence")
	done.EndedAt = done.CreatedAt.Add(time.Minute)
	done.Event.Context = json.RawMessage(`{"number":9,"pull_request":{"number":9,"user":{"login":"ana"}}}`)
	a.seed(done)
	a.do(as(byAna, get("", "/tasks?for=you"))).has(t, http.StatusOK, "ended, not opened since", `id="n-you">1<`)
	a.do(as(byZed, get("", "/tasks?for=you"))).has(t, http.StatusOK, "Nothing for you.")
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
