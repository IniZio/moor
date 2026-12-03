package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const fridgeSpec = `hosts:
  - download.redis.io
  - api.example.com: ["POST /widen"]
secrets:
  quay:
    hosts: [quay.io]
    secret: stored
    send: {basic_user: "oursky+smartfridge"}
    allow: ["GET /v2/oursky/**"]
`

// saveSpec stores a version of the repository's spec as the editor's save does.
func (a *app) saveSpec(repo domain.Repo, base int, text string) {
	a.t.Helper()
	w := domain.RepoSpecWrite{Repo: repo, Base: base, Text: text, By: "Mia", At: time.Now()}
	if _, err := a.store().SaveRepoSpec(context.Background(), w); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) boxPolicy(tk tokens, task domain.TaskID) wire.Policy {
	a.t.Helper()
	got := a.do(asProxy(http.MethodGet, "/internal/policy/"+string(task), tk.mint(task, domain.BoxProxy), ""))
	var p wire.Policy
	if err := json.Unmarshal([]byte(got.body), &p); err != nil || got.code != http.StatusOK {
		a.t.Fatalf("policy of %s: %d %v %s", task, got.code, err, got.body)
	}
	return p
}

// rulesFor are the policy's rules that name host, in the order the proxy tries them.
func rulesFor(p wire.Policy, host string) []wire.PolicyRule {
	var out []wire.PolicyRule
	for _, r := range p.Rules {
		if slices.Contains(r.Hosts, host) {
			out = append(out, r)
		}
	}
	return out
}

func TestARepoSpecHostReachesThatRepositorysTasksWithNoCredential(t *testing.T) {
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, fridgeSpec)
	got := rulesFor(a.boxPolicy(tk, "41"), "download.redis.io")
	if len(got) != 1 || got[0].Credential != "" || !slices.Equal(got[0].Allow, []string{"GET|HEAD /**"}) {
		t.Fatalf("download.redis.io rules %+v, want one read-only rule with no credential", got)
	}
	desk := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.DeskProxy), ""))
	desk.lacks(t, "download.redis.io")
}

func TestARepoSpecReachesNoTaskOfAnotherRepository(t *testing.T) {
	a, tk := accessApp(t)
	other := domain.Repo{Host: "github.com", Path: "example-org/other"}
	a.saveSpec(other, 0, fridgeSpec)
	if got := rulesFor(a.boxPolicy(tk, "41"), "download.redis.io"); len(got) != 0 {
		t.Fatalf("a task on shop-web got another repository's host: %+v", got)
	}
}

func TestARepoSpecNeverWidensAnOrgRule(t *testing.T) {
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, fridgeSpec)
	for _, r := range rulesFor(a.boxPolicy(tk, "41"), "api.example.com") {
		if slices.Contains(r.Allow, "POST /widen") {
			t.Fatalf("rule %q lets POST /widen reach api.example.com, which the org staging rule refuses", r.Name)
		}
	}
}

func TestARepoSpecSecretWithNoStoredValueAddsNoCredential(t *testing.T) {
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, fridgeSpec)
	got := slices.DeleteFunc(rulesFor(a.boxPolicy(tk, "41"), "quay.io"), func(r wire.PolicyRule) bool { return r.Inject == nil })
	if len(got) != 1 || got[0].Set || got[0].Inject == nil || got[0].Inject.BasicUser != "oursky+smartfridge" {
		t.Fatalf("quay.io rules %+v, want the secret's rule with its credential not set", got)
	}
	body := `{"task":"41","credential":"` + got[0].Credential + `"}`
	if v := a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body)); v.code != http.StatusNotFound {
		t.Errorf("the value of a repo secret with none stored: %d %s", v.code, v.body)
	}
}

func TestSavingARepoSpecMovesTheRunningTasksPolicyVersion(t *testing.T) {
	a, tk := accessApp(t)
	before := a.boxPolicy(tk, "41").Version
	a.saveSpec(shopWeb, 0, "hosts: [download.redis.io]\n")
	if after := a.boxPolicy(tk, "41").Version; after <= before {
		t.Fatalf("policy version %d after a repo spec save, %d before: want it to move up", after, before)
	}
}

func TestAPolicyReadNotesTheRepoSpecVersionItMergedOnce(t *testing.T) {
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, "hosts: [download.redis.io]\n")
	a.boxPolicy(tk, "41")
	a.boxPolicy(tk, "41")
	want := "repo spec: v1 " + domain.TextSum("hosts: [download.redis.io]\n")
	if n := strings.Count(a.do(get("Mia", "/api/tasks/41")).body, want); n != 1 {
		t.Fatalf("the task's events hold %q %d times, want once", want, n)
	}
}

func TestAllowForThisRepositorySavesARepoSpecVersionThatItsOtherTasksGet(t *testing.T) {
	a, tk := accessApp(t)
	a.seed(seeded("43", 2, domain.Running, "Mia"))
	a.report(tk, "41", fontsReport)
	before := a.current()
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, ">This repository<", `"action":"allow_repo"`)
	a.decideOn("41", 0, "allow_repo").has(t, http.StatusOK, "Added fonts.example.com to the spec of example-org/shop-web as v1")
	if after := a.current(); after.Version != before.Version || after.Text != before.Text {
		t.Errorf("settings moved from v%d to v%d", before.Version, after.Version)
	}
	spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb)
	if err != nil || spec.N != 1 || !strings.Contains(spec.Text, "fonts.example.com") || !strings.Contains(spec.Note, "task #41") {
		t.Fatalf("repo spec v%d %q note %q (%v), want v1 with fonts.example.com noting task #41", spec.N, spec.Text, spec.Note, err)
	}
	for _, task := range []domain.TaskID{"41", "43"} {
		if got := rulesFor(a.boxPolicy(tk, task), "fonts.example.com"); len(got) == 0 || !slices.Contains(got[0].Allow, "GET /css") {
			t.Errorf("task %s: fonts.example.com rules %+v, want GET /css allowed", task, got)
		}
	}
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Allowed for this repository")
	page.lacks(t, `>Allow ▾</button>`)
}

func TestAllowForThisRepositoryRefusesAHostAnOrgRuleCovers(t *testing.T) {
	a, tk := accessApp(t)
	a.report(tk, "41", itemsReport)
	if got := a.decideOn("41", 0, "allow_repo"); got.code != http.StatusConflict {
		t.Fatalf("allow_repo on a request the org staging rule refused: %d %s", got.code, got.body)
	}
	if _, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err == nil {
		t.Error("a refused allow_repo saved a repo spec")
	}
}
