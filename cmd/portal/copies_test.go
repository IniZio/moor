package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const copyPath = "/internal/tasks/%s/copies/github.com/example-org/shop-web"

// armOf is a running task a Try measures that belongs to the arm run, naming shop-web and, when home is set, the
// home repository in its row.
func armOf(id, arm string, home bool) domain.Task {
	t := measured(id)
	t.ArmRun = domain.TaskID(arm)
	t.Repos = []domain.TaskRepo{{Repo: t.Repo}}
	if home {
		t.Repos = append(t.Repos, domain.TaskRepo{Repo: domain.Repo{Host: "github.com", Path: "example-org/home"}})
	}
	return t
}

func copyReq(method, id, tok, path, body string) req {
	return asProxy(method, strings.Replace(path, "%s", id, 1), tok, body)
}

func TestAProxyLoadsAndSavesTheCopyOfAnArmThroughItsTaskRow(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seed(armOf("81", "81", false), armOf("82", "81", true), armOf("83", "83", false))
	tk := newTokens(a.key)
	tok := func(id string) string { return tk.mint(domain.TaskID(id), domain.BoxProxy) }
	get := func(id string, after string) reply {
		return a.do(copyReq(http.MethodGet, id, tok(id), copyPath+"?after="+after, ""))
	}
	put := func(id, body string) reply { return a.do(copyReq(http.MethodPut, id, tok(id), copyPath, body)) }

	get("81", "0").has(t, http.StatusNoContent)

	first := `{"version":0,"seeded":{"refs":{"refs/heads/main":"c0ffee"},"newest":90},"branches":[{"name":"deps/lodash","sha":"abc"}],"pulls":[],"bundle":"b2JqZWN0cw=="}`
	put("81", first).has(t, http.StatusOK, `{"version":1}`)
	loaded := get("81", "0")
	loaded.has(t, http.StatusOK, `"version":1`, `"seeded":{"refs":{"refs/heads/main":"c0ffee"},"newest":90}`, `"name":"deps/lodash"`, `"bundle":"b2JqZWN0cw=="`)
	get("81", "1").has(t, http.StatusNoContent)
	// Another task of the arm reads and extends the same copy: the arm comes from the task's row, never from the path.
	next := `{"version":1,"seeded":{"refs":{"refs/heads/main":"other"},"newest":1},"branches":[{"name":"deps/lodash","sha":"abc"},{"name":"deps/react","sha":"def"}],"pulls":[]}`
	put("82", next).has(t, http.StatusOK, `{"version":2}`)
	newer := get("81", "1")
	newer.has(t, http.StatusOK, `"version":2`, `"name":"deps/react"`)
	newer.lacks(t, `"seeded"`)
	get("82", "0").has(t, http.StatusOK, `"version":2`, `"refs":{"refs/heads/main":"c0ffee"}`)

	// A save from an older read gets the stored version, and one that holds less is refused.
	conflict := put("81", `{"version":1,"branches":[{"name":"deps/lodash"}],"pulls":[]}`)
	conflict.has(t, http.StatusConflict, `{"version":2}`)
	put("81", `{"version":2,"branches":[{"name":"deps/lodash"}],"pulls":[]}`).has(t, http.StatusUnprocessableEntity)
	get("81", "1").has(t, http.StatusOK, `"version":2`)

	// A repository in another spelling is the same copy, and another arm has its own.
	a.do(asProxy(http.MethodGet, "/internal/tasks/81/copies/GitHub.com/Example-Org/Shop-Web?after=2", tok("81"), "")).has(t, http.StatusNoContent)
	get("83", "0").has(t, http.StatusNoContent)
}

func TestACopyRouteAnswersOnlyTheBoxProxyOfAMeasuredTaskForARepositoryItsRowNames(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	plain := seeded("85", 1, domain.Running, "Mia")
	plain.Repos = []domain.TaskRepo{{Repo: plain.Repo}}
	a.seed(armOf("81", "81", false), armOf("82", "81", true), plain)
	tk := newTokens(a.key)
	body := `{"version":0,"branches":[],"pulls":[]}`
	for name, c := range map[string]struct {
		id, token, path string
		want            int
	}{
		"no token":                   {"81", "", copyPath, http.StatusUnauthorized},
		"the desk proxy's token":     {"81", tk.mint("81", domain.DeskProxy), copyPath, http.StatusUnauthorized},
		"another task's token":       {"81", tk.mint("82", domain.BoxProxy), copyPath, http.StatusUnauthorized},
		"a task no Try measures":     {"85", tk.mint("85", domain.BoxProxy), copyPath, http.StatusUnauthorized},
		"a repository the row lacks": {"81", tk.mint("81", domain.BoxProxy), "/internal/tasks/%s/copies/github.com/example-org/home", http.StatusNotFound},
		"a stranger's repository":    {"82", tk.mint("82", domain.BoxProxy), "/internal/tasks/%s/copies/github.com/other-org/shop-web", http.StatusNotFound},
		"another host":               {"81", tk.mint("81", domain.BoxProxy), "/internal/tasks/%s/copies/gitlab.com/example-org/shop-web", http.StatusNotFound},
	} {
		for _, m := range []string{http.MethodGet, http.MethodPut} {
			b := ""
			if m == http.MethodPut {
				b = body
			}
			if got := a.do(copyReq(m, c.id, c.token, c.path, b)); got.code != c.want {
				t.Errorf("%s %s: %d, want %d: %s", m, name, got.code, c.want, got.body)
			}
		}
	}
	// A repository its row names beyond its own is open, in any case.
	a.do(copyReq(http.MethodPut, "82", tk.mint("82", domain.BoxProxy), "/internal/tasks/%s/copies/github.com/Example-Org/HOME", body)).has(t, http.StatusOK, `{"version":1}`)
	// The body and the query are checked.
	box := tk.mint("81", domain.BoxProxy)
	a.do(copyReq(http.MethodPut, "81", box, copyPath, `{"version":0,"surprise":1}`)).has(t, http.StatusBadRequest)
	a.do(copyReq(http.MethodPut, "81", box, copyPath, `{"version":-1,"branches":[],"pulls":[]}`)).has(t, http.StatusBadRequest)
	a.do(copyReq(http.MethodGet, "81", box, copyPath+"?after=x", "")).has(t, http.StatusBadRequest)
}

// The page of a pull request a measured task opened on its shadow shows the copy its arm holds of the task's
// repository, and the task's row of the older table only when the arm has none.
func TestAShadowPullPageReadsTheArmsCopyBeforeTheOldRow(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.seed(armOf("81", "81", false), armOf("82", "81", false), armOf("86", "86", false))
	db, ctx := a.store(), context.Background()
	pull := func(title string) domain.ShadowMade {
		return domain.ShadowMade{Pulls: []domain.ShadowPull{{Number: 91, Title: title, Head: "deps/lodash", Base: "main"}}}
	}
	for _, id := range []domain.TaskID{"81", "86"} {
		if err := db.SaveShadow(ctx, id, domain.ShadowSaved{Made: pull("Old title")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SaveCopy(ctx, "81", shopWeb, 0, domain.CopySaved{Made: pull("New title")}); err != nil {
		t.Fatal(err)
	}
	a.do(get("Mia", "/tasks/81/shadow/pulls/91")).has(t, http.StatusOK, "New title")
	a.do(get("Mia", "/tasks/82/shadow/pulls/91")).has(t, http.StatusOK, "New title")
	a.do(get("Mia", "/tasks/86/shadow/pulls/91")).has(t, http.StatusOK, "Old title")
}
