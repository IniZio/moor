package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Synthetic values, never real ones.
const (
	stagingValue = "synthetic-staging-7d1e"
	modelValue   = "synthetic-model-93ab"
)

var accessDoc = `credentials:
  staging:
    value: ` + stagingValue + `
  anthropic:
    value: ` + modelValue + `
rules:
  staging:
    hosts: [api.example.com]
    credential: staging
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**"]
    ask: ["DELETE /items/*"]
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: "*"
`

func accessApp(t *testing.T) (*app, tokens) {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" })
	a.do(put("Mia", 0, accessDoc)).has(t, http.StatusOK)
	a.seed(seeded("41", 1, domain.Running, "Mia"), kept("42", domain.Done, -time.Minute))
	return a, newTokens(a.key)
}

func kept(id string, state domain.State, in time.Duration) domain.Task {
	t := seeded(id, 3, state, "Mia")
	t.KeepUntil = time.Now().Add(in)
	return t
}

func TestADoneTaskKeepsItsPolicyUntilItsKeepWindowEnds(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(kept("43", domain.Done, time.Hour), kept("44", domain.Failed, time.Hour))
	desk := a.do(asProxy(http.MethodGet, "/internal/policy/43", tk.mint("43", domain.DeskProxy), ""))
	desk.has(t, http.StatusOK, `"api.anthropic.com"`)
	value := a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("43", domain.DeskProxy), `{"task":"43","credential":"anthropic"}`))
	value.has(t, http.StatusOK, modelValue)
	for _, id := range []string{"42", "44"} {
		got := a.do(asProxy(http.MethodGet, "/internal/policy/"+id, tk.mint(domain.TaskID(id), domain.DeskProxy), ""))
		got.has(t, http.StatusUnauthorized)
	}
}

func asProxy(method, path, token, body string) req {
	return req{method: method, path: path, json: body != "", body: body, headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestEachProxyReadsItsOwnPolicyWithoutValues(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	box := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	box.has(t, http.StatusOK, `"GET /**"`, `"DELETE /items/*"`, `"credential":"staging","set":true`, `"path":"example-org/shop-web"`)
	box.lacks(t, stagingValue, modelValue, "anthropic", "portal.example.com")
	desk := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.DeskProxy), ""))
	desk.has(t, http.StatusOK, `"portal.example.com"`, `"api.anthropic.com"`, `"credential":"anthropic"`)
	desk.lacks(t, stagingValue, modelValue, "api.example.com")
	for name, r := range map[string]req{
		"no token":         asProxy(http.MethodGet, "/internal/policy/41", "", ""),
		"another task's":   asProxy(http.MethodGet, "/internal/policy/41", tk.mint("42", domain.BoxProxy), ""),
		"an ended task's":  asProxy(http.MethodGet, "/internal/policy/42", tk.mint("42", domain.BoxProxy), ""),
		"a forged kind":    asProxy(http.MethodGet, "/internal/policy/41", "desk."+strings.SplitN(tk.mint("41", domain.BoxProxy), ".", 2)[1], ""),
		"a person, signed": {method: http.MethodGet, path: "/internal/policy/41", person: "Mia"},
	} {
		if got := a.do(r); got.code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, got.code, got.body)
		}
	}
}

func TestAValueLeavesThePortalOnlyForTheProxyThatAddsIt(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	ask := func(kind domain.ProxyKind, name string) reply {
		return a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", kind), `{"task":"41","credential":"`+name+`"}`))
	}
	ask(domain.BoxProxy, "staging").has(t, http.StatusOK, stagingValue)
	ask(domain.DeskProxy, "anthropic").has(t, http.StatusOK, modelValue)
	for _, got := range []reply{ask(domain.BoxProxy, "anthropic"), ask(domain.DeskProxy, "staging")} {
		if got.code != http.StatusNotFound {
			t.Errorf("a proxy got another proxy's value: %d", got.code)
		}
		got.lacks(t, stagingValue, modelValue)
	}
}

func TestAGitHubRefusalReachesTheProxyAsItsReasonAndNotAsAServerError(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	cur := r.current()
	rules := "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"
	r.do(put("Mia", cur.Version, cur.Text+rules)).has(t, http.StatusOK)
	reads := seeded("41", 1, domain.Running, "Mia")
	reads.Repos = []domain.TaskRepo{{Repo: reads.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	r.seed(reads)
	tk := newTokens(r.key)
	ask := func() reply {
		return r.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), `{"task":"41","credential":"github"}`))
	}
	ask().has(t, http.StatusOK, "fake-token-4242")
	r.fake.Uninstall("example-org")
	got := ask()
	got.has(t, http.StatusFailedDependency, "not installed on example-org", "example-org/shop-web", "organisation owner of example-org can add it")
	got.lacks(t, "PRIVATE KEY", "fake-token")
}

type blockedSnap struct {
	Blocked []struct {
		ID      int64  `json:"id"`
		Count   int    `json:"count"`
		Request string `json:"request"`
	} `json:"blocked_requests"`
}

func (a *app) allowBlocked(n int) (int, current) {
	a.t.Helper()
	var snap blockedSnap
	got := a.do(get("Mia", "/api/tasks/41"))
	if err := json.Unmarshal([]byte(got.body), &snap); err != nil || len(snap.Blocked) <= n {
		a.t.Fatalf("snapshot %v: %s", err, got.body)
	}
	path := "/api/tasks/41/blocked/" + strconv.FormatInt(snap.Blocked[n].ID, 10)
	allowed := a.do(req{method: http.MethodPost, path: path, person: "Ana", json: true, body: `{"action":"allow"}`})
	var line struct{ Line, Version int }
	if err := json.Unmarshal([]byte(allowed.body), &line); err != nil || allowed.code != http.StatusOK {
		a.t.Fatalf("allow: %d %s", allowed.code, allowed.body)
	}
	cur := a.current()
	if cur.Version != line.Version {
		a.t.Fatalf("allow saved v%d, the newest is v%d", line.Version, cur.Version)
	}
	return line.Line, cur
}

func TestABlockedRequestShowsOnTheTaskAndAllowAddsARule(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"fonts.example.com","port":443,"method":"GET","path":"/css","entry":"GET /css","reason":"host_not_allowed"}`
	for range 2 {
		a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	}
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "1 blocked request", "fonts.example.com GET /css", "Allow")
	line, cur := a.allowBlocked(0)
	if lines := strings.Split(cur.Text, "\n"); line < 1 || lines[line-1] != "      - GET /css" {
		t.Fatalf("line %d of v%d:\n%s", line, cur.Version, cur.Text)
	}
	a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), "")).has(t, http.StatusOK, `"fonts.example.com"`, `"GET /css"`)
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed")
}

func TestAllowOnAnAskedRequestMovesItsEntryToAllow(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"api.example.com","port":443,"method":"DELETE","path":"/items/3","rule":"staging","entry":"DELETE /items/*","reason":"needs_approval"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	line, cur := a.allowBlocked(0)
	if lines := strings.Split(cur.Text, "\n"); !strings.Contains(lines[line-1], "DELETE /items/*") || strings.Contains(cur.Text, "ask:") {
		t.Fatalf("line %d of v%d:\n%s", line, cur.Version, cur.Text)
	}
}

func TestThePolicyNamesTheDefaultBranchReadOnceFromGitHub(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.fake.SetDefaultBranch("example-org/shop-web", "trunk")
	r.seed(seeded("41", 1, domain.Running, "Mia"))
	tk := newTokens(r.key)
	for _, kind := range []domain.ProxyKind{domain.BoxProxy, domain.DeskProxy, domain.BoxProxy} {
		r.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", kind), "")).has(t, http.StatusOK, `"default_branch":"trunk"`)
	}
	reads := 0
	for _, c := range r.fake.Calls() {
		if c.Method == http.MethodGet && c.Path == "/repos/example-org/shop-web" {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("the portal read the repository %d times, want once", reads)
	}
}

func TestWithoutAGitHubAppTheDefaultBranchIsUnknown(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	got := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	got.has(t, http.StatusOK)
	got.lacks(t, "default_branch")
}

func TestARefusedPushShowsAsNeverAllowed(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"github.com","port":443,"method":"POST","path":"/example-org/shop-web.git/git-receive-pack","rule":"github-git","reason":"push_not_allowed","detail":"pushing tags is not allowed from a task"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "pushing tags is not allowed from a task")
	if strings.Contains(page.body, ">Allow<") {
		t.Errorf("a refused push offers Allow")
	}
	a.do(get("Mia", "/api/tasks/41")).has(t, http.StatusOK, "push_not_allowed")
}

func TestAPushToAProtectedBranchShowsItsBranchAndPatternWithoutAllow(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	detail := `pushing to release/2 is not allowed from a task: it matches \"release/**\" in protected_branches of the settings`
	report := `{"task":"41","host":"github.com","port":443,"method":"POST","path":"/example-org/shop-web.git/git-receive-pack","rule":"github-git","reason":"branch_protected","detail":"` + detail + `"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "pushing to release/2 is not allowed from a task", "protected_branches of the settings")
	if strings.Contains(page.body, ">Allow<") {
		t.Errorf("a protected branch push offers Allow")
	}
	a.do(get("Mia", "/api/tasks/41")).has(t, http.StatusOK, "branch_protected")
}

func TestAMergeShowsAsNeverAllowed(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"api.github.com","port":443,"method":"POST","path":"/graphql","rule":"github-api","reason":"merge_not_allowed","detail":"merging is not allowed from a task (mutation mergePullRequest)"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Merging is never allowed")
	a.do(get("Mia", "/api/tasks/41")).has(t, http.StatusOK, "mergePullRequest")
}

// pushing is a running task of a spec that pushes and opens pull requests.
func pushing(id string) domain.Task {
	t := fromSpec(seeded(id, 1, domain.Running, "Mia"), "dependency-audit")
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}
	return t
}

// measured is a task of the pr-evidence spec on shop-web that a Try started.
func measured(id string) domain.Task {
	t := fromSpec(seeded(id, 1, domain.Running, "Mia"), "pr-evidence")
	t.Event.Group = t.Event.Group.ForTry("t1")
	return t
}

func TestATasksGitHubTokenAsksWhatItsSpecDeclaresAndATryAsksItAtReadLevel(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	cur := r.current()
	rules := "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"
	r.do(put("Mia", cur.Version, cur.Text+rules)).has(t, http.StatusOK)
	opens := pushing("41")
	try := measured("43")
	try.Repos = opens.Repos
	reader := seeded("46", 1, domain.Running, "Mia")
	reader.Repos = []domain.TaskRepo{{Repo: reader.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	r.seed(opens, try, fromSpec(seeded("44", 1, domain.Running, "Mia"), "pr-evidence"), seeded("45", 1, domain.Running, "Mia"), reader)
	tk := newTokens(r.key)
	asked := func(id string) map[string]string {
		before := len(r.tokensFor("shop-web"))
		r.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint(domain.TaskID(id), domain.BoxProxy), `{"task":"`+id+`","credential":"github"}`)).has(t, http.StatusOK)
		got := r.tokensFor("shop-web")
		if len(got) == before {
			t.Fatalf("task %s: no token request", id)
		}
		return got[len(got)-1].Permissions
	}
	read := map[string]string{"contents": "read", "pull_requests": "read"}
	if got, want := asked("41"), map[string]string{"contents": "write", "pull_requests": "write"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a Run that pushes and opens asked %v, want %v", got, want)
	}
	if got := asked("43"); !reflect.DeepEqual(got, read) {
		t.Errorf("its Try asked %v, want %v", got, read)
	}
	if got := asked("46"); !reflect.DeepEqual(got, read) {
		t.Errorf("a free prompt given read asked %v, want %v", got, read)
	}
	for _, id := range []string{"44", "45"} {
		before := len(r.tokensFor("shop-web"))
		r.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint(domain.TaskID(id), domain.BoxProxy), `{"task":"`+id+`","credential":"github"}`)).has(t, http.StatusNotFound)
		if got := r.tokensFor("shop-web"); len(got) != before {
			t.Errorf("task %s, granted nothing, asked for a token: %+v", id, got[before:])
		}
	}
	none := r.do(asProxy(http.MethodGet, "/internal/policy/44", tk.mint("44", domain.BoxProxy), ""))
	none.has(t, http.StatusOK, `"credential":"github","set":false`, `"ungranted":{"spec":"pr-evidence","credentials":["github"]}`)
	r.do(asProxy(http.MethodGet, "/internal/policy/45", tk.mint("45", domain.BoxProxy), "")).has(t, http.StatusOK, `"ungranted":{"spec":"task/45","credentials":["github"]}`)
	run := r.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	run.has(t, http.StatusOK, `"credential":"github","set":true`)
	run.lacks(t, "read_only")
	run.has(t, http.StatusOK, `"ungranted":{"spec":"dependency-audit","credentials":null,"granted_only":["github"],"granted":[{"host":"github.com","path":"example-org/shop-web"}]}`)
	r.do(asProxy(http.MethodGet, "/internal/policy/43", tk.mint("43", domain.BoxProxy), "")).has(t, http.StatusOK, `"read_only":true`)
}

func TestARunOfASpecKeepsTheForgeActionsItsSpecDeclares(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	before := r.ids()
	mia.call(req{method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", json: true, body: `{"input":"example-org/shop-web"}`}).has(t, http.StatusOK)
	tk := h.load(newIDs(before, r.ids())[0])
	if want := []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}; !reflect.DeepEqual(tk.Grant(tk.Repo), want) {
		t.Fatalf("forge %v, want %v", tk.Repos, want)
	}
}

// lastRelease reads a policy as the proxy of the release before per-repository grants does, which a task started then
// keeps: a credential ungranted.credentials names is withheld on every call, and a rule's set says whether it is added.
type lastRelease struct {
	Rules     []lastReleaseRule `json:"rules"`
	Ungranted *struct {
		Credentials []string `json:"credentials"`
	} `json:"ungranted"`
}

func (p lastRelease) adds(credential string) bool {
	if p.Ungranted != nil && slices.Contains(p.Ungranted.Credentials, credential) {
		return false
	}
	return slices.ContainsFunc(p.Rules, func(r lastReleaseRule) bool { return r.Credential == credential && r.Set })
}

type lastReleaseRule struct {
	Credential string `json:"credential"`
	Set        bool   `json:"set"`
}

func TestTheProxyATaskStartedOnTheLastReleaseAddsTheGitHubCredentialOnlyWhenTheTaskWasGrantedRead(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	cur := r.current()
	rules := "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"
	r.do(put("Mia", cur.Version, cur.Text+rules)).has(t, http.StatusOK)
	reader := seeded("41", 1, domain.Running, "Mia")
	reader.Repos = []domain.TaskRepo{{Repo: reader.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	r.seed(reader, fromSpec(seeded("44", 1, domain.Running, "Mia"), "pr-evidence"))
	tk := newTokens(r.key)
	for id, want := range map[domain.TaskID]bool{"41": true, "44": false} {
		got := r.do(asProxy(http.MethodGet, "/internal/policy/"+string(id), tk.mint(id, domain.BoxProxy), ""))
		got.has(t, http.StatusOK)
		var old lastRelease
		if err := json.Unmarshal([]byte(got.body), &old); err != nil {
			t.Fatal(err)
		}
		if old.adds("github") != want {
			t.Errorf("task %s: the last release's proxy adds the github credential: %v, want %v, from %s", id, !want, want, got.body)
		}
	}
}
