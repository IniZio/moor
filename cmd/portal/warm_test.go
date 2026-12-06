package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

const buildRules = "rules:\n" +
	"  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n" +
	"  github-api:\n    hosts: [api.github.com]\n    credential: github\n    inject: {header: Authorization, form: \"token {secret}\"}\n    allow: [\"GET /repos/{repo}/**\"]\n" +
	"  npm:\n    hosts: [registry.npmjs.org]\n    allow: [\"GET /**\"]\n" +
	"  staging:\n    hosts: [api.example.com]\n    credential: staging\n    inject: {header: Authorization, form: \"Bearer {secret}\"}\n    allow: [\"GET /**\"]\n"

// building puts a warm build of shop-web on build-1 in the building state and gives its row.
func (a *app) building() domain.WarmRow {
	a.t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, a.dsn)
	if err != nil {
		a.t.Fatal(err)
	}
	defer db.Close()
	w := domain.WarmRow{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Machine: "build-1", Key: "k1", Branch: "main", Commit: "c1", QueuedAt: time.Now()}
	if _, err := db.QueueWarm(ctx, w); err != nil {
		a.t.Fatal(err)
	}
	w, ok, err := db.NextWarm(ctx, "build-1")
	if err != nil || !ok {
		a.t.Fatalf("next warm build: %v, %v", ok, err)
	}
	return w
}

func TestTheRunPageAndTheTaskJSONSayWhichWarmStateTheBoxStartedFrom(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	task := seeded("7", 0, domain.Queued, "Mia")
	task.Runner = "build-1"
	a.seed(task)
	line := "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago"
	a.play("7",
		stateRow(t0, "", "queued", "started by Mia"),
		stateRow(t0.Add(6*time.Second), "queued", "starting", "slot taken on build-1"),
		noteRow(t0.Add(7*time.Second), domain.NoteText(domain.PhaseWarm, line)),
		noteRow(t0.Add(10*time.Second), "desk up: build-1"),
	)
	a.do(get("Mia", "/tasks/7/setup")).has(t, http.StatusOK, line)
	a.do(get("Mia", "/api/tasks/7")).has(t, http.StatusOK, `"warm_state":"`+line+`"`)
}

func TestAWarmBuildsProxyMayFetchItsRepositoryAndThePublicHostsAndNothingElse(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.setSecrets(map[string]string{"staging/value": stagingValue})
	cur := r.current()
	r.do(put("Mia", cur.Version, cur.Text+buildRules)).has(t, http.StatusOK)
	w := r.building()
	tk := newTokens(r.key)
	box := tk.mint(w.Build(), domain.BoxProxy)
	policy := r.do(asProxy(http.MethodGet, "/internal/policy/"+string(w.Build()), box, ""))
	policy.has(t, http.StatusOK, `"GET /{repo}.git/info/refs"`, `"POST /{repo}.git/git-upload-pack"`, `"registry.npmjs.org"`, `"default_branch":"main"`)
	policy.lacks(t, "api.example.com", "api.github.com", `"GET|POST /{repo}.git/**"`, stagingValue)
	value := r.do(asProxy(http.MethodPost, "/internal/credentials/value", box, `{"task":"`+string(w.Build())+`","credential":"github"}`))
	value.has(t, http.StatusOK, "fake-token-4242")
	asked := r.fake.TokenRequests()
	if got := asked[len(asked)-1].Permissions; len(got) != 1 || got["contents"] != "read" {
		t.Errorf("the build's token asked for %v, want contents: read alone", got)
	}
	staging := r.do(asProxy(http.MethodPost, "/internal/credentials/value", box, `{"task":"`+string(w.Build())+`","credential":"staging"}`))
	staging.lacks(t, stagingValue)
	if staging.code != http.StatusNotFound {
		t.Errorf("the staging value for a build: %d", staging.code)
	}
	other := w
	other.Key = "k2"
	for name, req := range map[string]req{
		"its desk token":         asProxy(http.MethodGet, "/internal/policy/"+string(w.Build()), tk.mint(w.Build(), domain.DeskProxy), ""),
		"a build that is not on": asProxy(http.MethodGet, "/internal/policy/"+string(other.Build()), tk.mint(other.Build(), domain.BoxProxy), ""),
		"another build's token":  asProxy(http.MethodGet, "/internal/policy/"+string(w.Build()), tk.mint(other.Build(), domain.BoxProxy), ""),
	} {
		if got := r.do(req); got.code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, got.code, got.body)
		}
	}
}

const submoduleGit = "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow:\n" +
	"      - \"GET|POST /{repo}.git/**\"\n      - \"GET|POST /example-org/*.git/**\"\n" +
	"      - \"GET /example-lib/widgets/info/refs\"\n      - \"POST /example-lib/widgets/git-upload-pack\"\n" +
	"      - \"GET /example-org/shop-web/archive/**\"\n"

func TestAWarmBuildMayFetchEveryRepositoryATasksGitRuleFetchesAndPushNone(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	cur := r.current()
	r.do(put("Mia", cur.Version, cur.Text+submoduleGit)).has(t, http.StatusOK)
	w := r.building()
	box := newTokens(r.key).mint(w.Build(), domain.BoxProxy)
	policy := r.do(asProxy(http.MethodGet, "/internal/policy/"+string(w.Build()), box, ""))
	policy.has(t, http.StatusOK, `"GET /{repo}.git/info/refs"`, `"POST /{repo}.git/git-upload-pack"`,
		`"GET /example-org/*.git/info/refs"`, `"POST /example-org/*.git/git-upload-pack"`,
		`"GET /example-lib/widgets/info/refs"`, `"POST /example-lib/widgets/git-upload-pack"`)
	policy.lacks(t, "receive-pack", ".git/**", "shop-web/archive", "GET|POST")
	r.do(asProxy(http.MethodPost, "/internal/credentials/value", box, `{"task":"`+string(w.Build())+`","credential":"github"}`)).has(t, http.StatusOK)
	asked := r.fake.TokenRequests()
	if got := asked[len(asked)-1]; len(got.Permissions) != 1 || got.Permissions["contents"] != "read" || len(got.Repositories) != 1 || got.Repositories[0] != "shop-web" {
		t.Errorf("the build's token asked for %v on %v, want contents: read on the task's one repository", got.Permissions, got.Repositories)
	}
}
