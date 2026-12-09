package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var uiKit = domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}

func granting(id string, actions ...domain.ForgeAction) domain.Task {
	t := seeded(id, 1, domain.Running, "Mia")
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: uiKit, Actions: actions}}
	return t
}

func TestThePolicyNamesARepositoryGrantedPushWithItsDefaultBranchReadOnce(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.fake.SetDefaultBranch("example-org/ui-kit", "trunk")
	r.seed(granting("41", domain.ForgeRead, domain.ForgePush))
	tk := newTokens(r.key)
	for _, kind := range []domain.ProxyKind{domain.BoxProxy, domain.DeskProxy, domain.BoxProxy} {
		r.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", kind), "")).
			has(t, http.StatusOK, `"pushes":[{"host":"github.com","path":"example-org/ui-kit","default_branch":"trunk"}]`)
	}
	reads := 0
	for _, c := range r.fake.Calls() {
		if c.Method == http.MethodGet && c.Path == "/repos/example-org/ui-kit" {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("the portal read ui-kit %d times, want once", reads)
	}
	r.value("41", `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`).has(t, http.StatusOK, "fake-token-4242")
	if repos, perms := r.lastToken(t); len(repos) != 1 || repos[0] != "ui-kit" || perms["contents"] != "write" {
		t.Errorf("the token for ui-kit asked for %v on %v, want contents: write on ui-kit alone", perms, repos)
	}
}

func TestThePolicyNamesNoPushForARepositoryGrantedReadAlone(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(granting("41", domain.ForgeRead))
	got := r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.BoxProxy), ""))
	got.has(t, http.StatusOK, `"path":"example-org/ui-kit"`)
	got.lacks(t, "pushes")
}
