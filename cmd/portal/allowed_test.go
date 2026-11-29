package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const readGit = "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow:\n" +
	"      - \"GET|POST /{repo}.git/**\"\n      - \"GET /{allowed}.git/info/refs\"\n      - \"POST /{allowed}.git/git-upload-pack\"\n"

func readRig(t *testing.T) *hookRig {
	t.Helper()
	r := newHookRig(t, defaultHome())
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL(), r.appKey, "example-org/ui-kit")+readGit)).has(t, http.StatusOK)
	return r
}

func (r *hookRig) value(task domain.TaskID, body string) reply {
	return r.do(asProxy(http.MethodPost, "/internal/credentials/value", newTokens(r.key).mint(task, domain.BoxProxy), body))
}

func (r *hookRig) lastToken(t *testing.T) ([]string, map[string]string) {
	t.Helper()
	asked := r.fake.TokenRequests()
	if len(asked) == 0 {
		t.Fatal("no token was minted")
	}
	return asked[len(asked)-1].Repositories, asked[len(asked)-1].Permissions
}

func readOnly(repos []string, perms map[string]string, name string) bool {
	return len(repos) == 1 && repos[0] == name && len(perms) == 1 && perms["contents"] == "read"
}

func TestATaskReadsAnAllowedRepositoryWithAReadTokenForItAlone(t *testing.T) {
	r := readRig(t)
	r.seed(seeded("41", 1, domain.Running, "Mia"))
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
	minted := len(r.fake.TokenRequests())
	off := r.value("41", `{"task":"41","credential":"github","repository":"example-org/lib"}`)
	off.has(t, http.StatusFailedDependency, "example-org/lib is not on the allowed list. Add it under repositories in Settings")
	off.lacks(t, "fake-token")
	if bad := r.value("41", `{"task":"41","credential":"github","repository":"../lib"}`); bad.code != http.StatusBadRequest {
		t.Errorf("a repository that is no owner/name: %d %s", bad.code, bad.body)
	}
	if got := len(r.fake.TokenRequests()); got != minted {
		t.Errorf("%d tokens were minted for repositories off the list", got-minted)
	}
}

func TestARepositoryTakenOffTheListGetsNoTokenAtTheNextRequest(t *testing.T) {
	r := readRig(t)
	r.seed(seeded("41", 1, domain.Running, "Mia"))
	ask := `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`
	r.value("41", ask).has(t, http.StatusOK)
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL(), r.appKey)+readGit)).has(t, http.StatusOK)
	r.value("41", ask).has(t, http.StatusFailedDependency, "example-org/ui-kit is not on the allowed list")
}

func TestOnlyARuleThatNamesAllowedGetsATokenForAnotherRepository(t *testing.T) {
	r := newHookRig(t, defaultHome())
	plain := "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n"
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL(), r.appKey, "example-org/ui-kit")+plain)).has(t, http.StatusOK)
	r.seed(seeded("41", 1, domain.Running, "Mia"))
	got := r.value("41", `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`)
	if got.code != http.StatusNotFound {
		t.Errorf("a token for ui-kit with no {allowed} entry: %d %s", got.code, got.body)
	}
}

func TestAWarmBuildReadsEveryAllowedRepositoryAndNoOther(t *testing.T) {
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
	r.value(w.Build(), `{"task":"`+build+`","credential":"github","repository":"example-org/lib"}`).has(t, http.StatusFailedDependency, "example-org/lib is not on the allowed list")
}

func TestAFetchOffTheListShowsWhatToAddAndNoAllow(t *testing.T) {
	a, tk := accessApp(t)
	report := `{"task":"41","host":"github.com","port":443,"method":"GET","path":"/example-org/lib.git/info/refs","rule":"github-git",` +
		`"reason":"request_not_allowed","detail":"example-org/lib is not on the allowed list. Add it under repositories in Settings to let tasks fetch it."}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Add example-org/lib under repositories in Settings")
	page.lacks(t, `value="allow"`)
}
