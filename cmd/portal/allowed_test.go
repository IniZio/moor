package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const readGit = "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow:\n" +
	"      - \"GET|POST /{repo}.git/**\"\n      - \"GET /{allowed}.git/info/refs\"\n      - \"POST /{allowed}.git/git-upload-pack\"\n"

func readRig(t *testing.T) *hookRig {
	t.Helper()
	r := newHookRig(t, defaultHome())
	r.setApp(r.appKey)
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL())+readGit)).has(t, http.StatusOK)
	r.allow("example-org/ui-kit")
	r.declare("example-org/shop-web", shopDefault, "../ui-kit.git")
	return r
}

func (r *hookRig) value(task domain.TaskID, body string) reply {
	return r.do(asProxy(http.MethodPost, "/internal/credentials/value", newTokens(r.key).mint(task, domain.BoxProxy), body))
}

// tokensFor lists the token requests that name repo. The portal's own background loops (the repository
// list refresh asks for an installation client with no repository) also mint tokens, so a test counts
// only the requests for the repository it is about.
func (r *hookRig) tokensFor(repo string) []githubtest.TokenRequest {
	var out []githubtest.TokenRequest
	for _, tr := range r.fake.TokenRequests() {
		if slices.Contains(tr.Repositories, repo) {
			out = append(out, tr)
		}
	}
	return out
}

func (r *hookRig) lastToken(t *testing.T) ([]string, map[string]string) {
	t.Helper()
	var asked []githubtest.TokenRequest
	for _, tr := range r.fake.TokenRequests() {
		if len(tr.Repositories) > 0 {
			asked = append(asked, tr)
		}
	}
	if len(asked) == 0 {
		t.Fatal("no token was minted")
	}
	return asked[len(asked)-1].Repositories, asked[len(asked)-1].Permissions
}

func readOnly(repos []string, perms map[string]string, name string) bool {
	return len(repos) == 1 && repos[0] == name && len(perms) == 1 && perms["contents"] == "read"
}

func TestATaskReadsAnAllowedRepositoryWithAReadTokenForItAlone(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(pushing("41"))
	policy := r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.BoxProxy), ""))
	policy.has(t, http.StatusOK, `"allowed":[{"host":"github.com","path":"example-org/shop-web"},{"host":"github.com","path":"example-org/ui-kit"}]`, `"GET /{allowed}.git/info/refs"`)
	r.value("41", `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`).has(t, http.StatusOK, "fake-token-4242")
	if repos, perms := r.lastToken(t); !readOnly(repos, perms, "ui-kit") {
		t.Errorf("the token for ui-kit asked for %v on %v, want contents: read on ui-kit alone", perms, repos)
	}
	for _, body := range []string{`{"task":"41","credential":"github"}`, `{"task":"41","credential":"github","repository":"Example-Org/Shop-Web"}`} {
		r.value("41", body).has(t, http.StatusOK, "fake-token-4242")
		if repos, perms := r.lastToken(t); len(repos) != 1 || repos[0] != "shop-web" || perms["contents"] != "write" {
			t.Errorf("%s: the token asked for %v on %v, want the task's own write token", body, perms, repos)
		}
	}
	minted := len(r.tokensFor("lib"))
	off := r.value("41", `{"task":"41","credential":"github","repository":"example-org/lib"}`)
	off.has(t, http.StatusFailedDependency, domain.NotReadable("example-org/lib"))
	off.lacks(t, "fake-token")
	if bad := r.value("41", `{"task":"41","credential":"github","repository":"../lib"}`); bad.code != http.StatusBadRequest {
		t.Errorf("a repository that is no owner/name: %d %s", bad.code, bad.body)
	}
	if got := len(r.tokensFor("lib")); got != minted {
		t.Errorf("%d tokens were minted for repositories off the list", got-minted)
	}
}

func TestOnlyARuleThatNamesAllowedGetsATokenForAnotherRepository(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	plain := "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n"
	r.setApp(r.appKey)
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL())+plain)).has(t, http.StatusOK)
	r.allow("example-org/ui-kit")
	r.declare("example-org/shop-web", shopDefault, "../ui-kit.git")
	r.seed(seeded("41", 1, domain.Running, "Mia"))
	got := r.value("41", `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`)
	if got.code != http.StatusNotFound {
		t.Errorf("a token for ui-kit with no {allowed} entry: %d %s", got.code, got.body)
	}
}

func TestAWarmBuildReadsEveryAllowedRepositoryAndNoOther(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	w := r.building()
	build := string(w.Build())
	box := newTokens(r.key).mint(w.Build(), domain.BoxProxy)
	policy := r.do(asProxy(http.MethodGet, "/internal/policy/"+build, box, ""))
	policy.has(t, http.StatusOK, `"path":"example-org/ui-kit"`, `"GET /{allowed}.git/info/refs"`, `"POST /{allowed}.git/git-upload-pack"`)
	policy.lacks(t, "receive-pack", "GET|POST")
	for repo, name := range map[string]string{"example-org/ui-kit": "ui-kit", "": "shop-web"} {
		r.value(w.Build(), `{"task":"`+build+`","credential":"github","repository":"`+repo+`"}`).has(t, http.StatusOK, "fake-token-4242")
		if repos, perms := r.lastToken(t); !readOnly(repos, perms, name) {
			t.Errorf("a build's token for %q asked for %v on %v, want contents: read on %s alone", repo, perms, repos, name)
		}
	}
	r.value(w.Build(), `{"task":"`+build+`","credential":"github","repository":"example-org/lib"}`).has(t, http.StatusFailedDependency, domain.NotReadable("example-org/lib"))
}

func TestAFetchOffTheListShowsWhatToAddAndNoAllow(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"github.com","port":443,"method":"GET","path":"/example-org/lib.git/info/refs","rule":"github-git",` +
		`"reason":"request_not_allowed","detail":"` + domain.NotReadable("example-org/lib") + `"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "example-org/lib is not this task&#39;s repository, a submodule on its default branch, or a pinned skill source")
	page.lacks(t, `value="allow"`)
}

const (
	fontsReport = `{"task":"41","host":"fonts.example.com","port":443,"method":"GET","path":"/css","entry":"GET /css","reason":"host_not_allowed"}`
	itemsReport = `{"task":"41","host":"api.example.com","port":443,"method":"POST","path":"/items","rule":"staging","entry":"POST /items","reason":"request_not_allowed"}`
)

func (a *app) report(tk tokens, task domain.TaskID, body string) {
	a.t.Helper()
	body = strings.Replace(body, `"task":"41"`, `"task":"`+string(task)+`"`, 1)
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint(task, domain.BoxProxy), body)).has(a.t, http.StatusNoContent)
}

// decideOn presses a choice on the task's blocked row n the way the Run page's button does.
func (a *app) decideOn(task string, n int, action string) reply {
	a.t.Helper()
	var snap blockedSnap
	got := a.do(get("Mia", "/api/tasks/"+task))
	if err := json.Unmarshal([]byte(got.body), &snap); err != nil || len(snap.Blocked) <= n {
		a.t.Fatalf("snapshot %v: %s", err, got.body)
	}
	path := "/api/tasks/" + task + "/blocked/" + strconv.FormatInt(snap.Blocked[n].ID, 10)
	return a.do(req{method: http.MethodPost, path: path, person: "Ana", form: url.Values{"action": {action}}, headers: map[string]string{"HX-Request": "true"}})
}

// ruleWith is the credential of the policy's rule that allows entry, and whether one does.
func ruleWith(t *testing.T, policy reply, entry string) (string, bool) {
	t.Helper()
	var p wire.Policy
	if err := json.Unmarshal([]byte(policy.body), &p); err != nil {
		t.Fatalf("policy: %v %s", err, policy.body)
	}
	for _, r := range p.Rules {
		if slices.Contains(r.Allow, entry) {
			return r.Credential, true
		}
	}
	return "", false
}

func TestAllowForThisTaskLetsThatTasksNextRequestThroughAndLeavesSettingsUnchanged(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	a.report(tk, "41", itemsReport)
	before := a.current()
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, `>Allow ▾</button>`, ">This task<", ">Always<", `"action":"allow_task"`)
	for n := range 2 {
		a.decideOn("41", n, "allow_task").has(t, http.StatusOK, "Allowed for task #41 only. It ends with the task; settings are unchanged.")
	}
	if after := a.current(); after.Version != before.Version || after.Text != before.Text {
		t.Errorf("settings moved from v%d to v%d", before.Version, after.Version)
	}
	policy := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	policy.has(t, http.StatusOK, `"hosts":["fonts.example.com"]`)
	if cred, ok := ruleWith(t, policy, "POST /items"); !ok || cred != "staging" {
		t.Errorf("POST /items rides on credential %q (%v), want the staging rule's own", cred, ok)
	}
	if cred, ok := ruleWith(t, policy, "GET /css"); !ok || cred != "" {
		t.Errorf("a new host's entry carries credential %q (%v), want none", cred, ok)
	}
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed for this task")
	page.lacks(t, `>Allow ▾</button>`)
}

func TestAThisTaskAllowEndsWithTheTaskAndNeverReachesAnotherTask(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 2, domain.Running, "Mia"))
	a.report(tk, "41", fontsReport)
	a.decideOn("41", 0, "allow_task").has(t, http.StatusOK)
	a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), "")).has(t, http.StatusOK, `"GET /css"`)
	a.do(asProxy(http.MethodGet, "/internal/policy/43", tk.mint("43", domain.BoxProxy), "")).lacks(t, "fonts.example.com", `"GET /css"`)
	a.report(tk, "43", fontsReport)
	a.do(get("Mia", "/tasks/43")).has(t, http.StatusOK, "1 blocked request", `>Allow ▾</button>`)

	db := a.store()
	ended, err := db.Load(context.Background(), "41")
	if err != nil {
		t.Fatal(err)
	}
	ended.State, ended.Failure, ended.EndedAt = domain.Failed, "the agent exited with code 1", time.Now()
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: ended}); err != nil {
		t.Fatal(err)
	}
	if got := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), "")); got.code != http.StatusUnauthorized {
		t.Errorf("an ended task's proxy still reads a policy: %d %s", got.code, got.body)
	}
}

func TestAllowAlwaysStillAddsASettingsLine(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 2, domain.Running, "Mia"))
	a.report(tk, "41", fontsReport)
	before := a.current()
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, `"action":"allow"`)
	a.decideOn("41", 0, "allow").has(t, http.StatusOK, "Added line", "to settings. Running tasks get it at their next request.")
	after := a.current()
	if after.Version != before.Version+1 || !strings.Contains(after.Text, "- GET /css") {
		t.Fatalf("v%d after v%d:\n%s", after.Version, before.Version, after.Text)
	}
	a.do(asProxy(http.MethodGet, "/internal/policy/43", tk.mint("43", domain.BoxProxy), "")).has(t, http.StatusOK, `"GET /css"`)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed always, in settings")
	page.lacks(t, "Allowed for this task")
}
