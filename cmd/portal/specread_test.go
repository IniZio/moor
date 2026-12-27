package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// apiRule is the GitHub API rule of the first settings, the one gh's token placeholder rides on.
const apiRule = "  github-api:\n    hosts: [api.github.com]\n    credential: github\n    inject: {header: Authorization, form: \"token {secret}\"}\n" +
	"    allow:\n      - \"GET /repos/{repo}/**\"\n      - \"GET|POST /repos/{repo}/pulls\"\n    box_env: {GH_TOKEN: placeholder}\n"

var shopTools = domain.Repo{Host: "github.com", Path: "example-org/shop-tools"}

// readListOfLib saves repo settings of repo that read shop-lib, as a person does on Repositories.
func readListOfLib(t *testing.T, save func(context.Context, domain.RepoSpecWrite) (domain.SettingsVersion, error), repo domain.Repo) {
	t.Helper()
	if _, err := save(context.Background(), domain.RepoSpecWrite{Repo: repo, Text: "read:\n  - github.com/" + string(shopLib.Path) + "\n", By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// specReadRig is a portal whose App is installed on shop-web, shop-lib and shop-api, whose settings fetch any read set
// member with git and read the task's own repository's API, and whose shop-web settings read shop-lib.
func specReadRig(t *testing.T) *hookRig {
	t.Helper()
	r := newHookRig(t, defaultHome())
	r.setApp(r.appKey)
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL())+readGit+apiRule)).has(t, http.StatusOK)
	r.allow(string(shopLib.Path), string(shopTools.Path))
	r.declare(string(shopWeb.Path), shopDefault)
	r.declare(string(shopTools.Path), shopDefault)
	readListOfLib(t, r.store().SaveRepoSpec, shopWeb)
	return r
}

func (r *hookRig) boxPolicy(t *testing.T, id domain.TaskID) wire.Policy {
	t.Helper()
	got := r.do(asProxy(http.MethodGet, "/internal/policy/"+string(id), newTokens(r.key).mint(id, domain.BoxProxy), ""))
	got.has(t, http.StatusOK)
	var p wire.Policy
	if err := json.Unmarshal([]byte(got.body), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func hasRepo(repos []wire.Repo, r domain.Repo) bool {
	return slices.ContainsFunc(repos, func(w wire.Repo) bool { return strings.EqualFold(w.Path, string(r.Path)) })
}

// libGrant is the GitHub API paths the policy opens on shop-lib, nil for none.
func libGrant(p wire.Policy) []string {
	for _, g := range p.APIGrants {
		if strings.EqualFold(g.Path, string(shopLib.Path)) {
			return g.Actions
		}
	}
	return nil
}

// A task on shop-web, whose repository settings read shop-lib, reads shop-lib with git and with gh, whatever started
// it, and pushes or writes nothing there: its token asks to read alone and the proxy opens only GitHub's read paths.
func TestARepositorysReadListGivesItsTasksReadOnTheListedRepositoryAndNoWrite(t *testing.T) {
	t.Parallel()
	r := specReadRig(t)
	saved := fromSpec(seeded("51", 1, domain.Running, "Mia"), "project-map")
	saved.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}
	prompt := seeded("52", 2, domain.Running, "Mia")
	prompt.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	for _, tk := range []domain.Task{saved, prompt} {
		r.seed(tk)
		wantReadOnlyOnLib(t, r, tk.ID)
	}
}

// wantReadOnlyOnLib checks that task id's proxy fetches shop-lib with a credential, opens its GitHub API to read, gives
// no push there, and gets a token that reads shop-lib alone.
func wantReadOnlyOnLib(t *testing.T, r *hookRig, id domain.TaskID) {
	t.Helper()
	p := r.boxPolicy(t, id)
	if !hasRepo(p.Allowed, shopLib) || p.Ungranted == nil || !hasRepo(p.Ungranted.Granted, shopLib) {
		t.Errorf("task %s: a git fetch of shop-lib gets no credential: allowed %v, ungranted %+v", id, p.Allowed, p.Ungranted)
	}
	if got := libGrant(p); !slices.Equal(got, []string{"read"}) {
		t.Errorf("task %s: GET /repos/example-org/shop-lib opens with %v, want read alone", id, got)
	}
	if slices.ContainsFunc(p.Pushes, func(w wire.PushTarget) bool { return strings.EqualFold(w.Path, string(shopLib.Path)) }) {
		t.Errorf("task %s may push to shop-lib: %+v", id, p.Pushes)
	}
	r.value(id, `{"task":"`+string(id)+`","credential":"github","repository":"example-org/shop-lib"}`).has(t, http.StatusOK, "fake-token")
	repos, perms := r.lastToken(t)
	if !readOnly(repos, perms, "shop-lib") || perms["pull_requests"] != "read" {
		t.Errorf("task %s: the token for shop-lib asks %v on %v, want contents and pull requests read on shop-lib alone", id, perms, repos)
	}
}

// A listed repository in another organisation, where the App has its own installation, is read with a token of that
// installation.
func TestAReadListedRepositoryOfAnotherOrganisationIsReadWithItsInstallationsToken(t *testing.T) {
	t.Parallel()
	r := specReadRig(t)
	r.fake.AddInstallation("other-org", false, "other-org/tools")
	r.portal.repos.Refresh(context.Background())
	if _, err := r.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopWeb, Base: 1, Text: "read:\n  - github.com/other-org/tools\n", By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tk := seeded("55", 1, domain.Running, "Mia")
	tk.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	r.seed(tk)
	r.value(tk.ID, `{"task":"55","credential":"github","repository":"other-org/tools"}`).has(t, http.StatusOK, "fake-token")
	if repos, perms := r.lastToken(t); !readOnly(repos, perms, "tools") {
		t.Errorf("the token for other-org/tools asks %v on %v, want read on tools alone", perms, repos)
	}
}

// readListCloneRig is cloneRig whose git rule fetches any read set member and whose shop-web settings read docs-site.
func readListCloneRig(t *testing.T) *replica {
	t.Helper()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web", "example-org/docs-site")
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL())+readGit)).has(t, http.StatusOK)
	_, db := p.tasks()
	if _, err := db.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopWeb, Text: "read:\n  - github.com/example-org/docs-site\n", By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p
}

// forge_clone checks out a repository the task's repository settings read for a task that pushes or reads its own
// repository, refuses it to a task with no access there, and refuses a repository in neither place with lines that
// lead with the repository settings.
func TestForgeCloneChecksOutARepositoryTheRepositorySettingsRead(t *testing.T) {
	t.Parallel()
	p := readListCloneRig(t)
	want := "github.com/example-org/docs-site is checked out at /workspace/docs-site at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"
	pushes, _ := startOn(t, p, domain.ForgeGrant{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}})
	if text, isErr := p.cloneTool(pushes, map[string]any{"repo": "example-org/docs-site"}); isErr || text != want {
		t.Errorf("a task that pushes shop-web: forge_clone answered error %v, %q, want %q", isErr, text, want)
	}
	other := domain.Repo{Host: "github.com", Path: "example-org/vault"}
	_, db := p.tasks()
	tk, err := db.Load(context.Background(), pushes)
	if err != nil {
		t.Fatal(err)
	}
	lines := domain.ForgeRefusal(other, tk.SpecRef(), "forge_clone", other.String(), true)
	if text, isErr := p.cloneTool(pushes, map[string]any{"repo": other.String()}); !isErr || text != lines || !strings.Contains(text, "target repo_spec") {
		t.Errorf("a repository in neither place: error %v, %q, want %q", isErr, text, lines)
	}
	cancelTask(t, p, pushes)
	reads, _ := startOn(t, p, domain.ForgeGrant{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}})
	if text, isErr := p.cloneTool(reads, map[string]any{"repo": "example-org/docs-site"}); isErr || text != want {
		t.Errorf("a task that reads shop-web: forge_clone answered error %v, %q, want %q", isErr, text, want)
	}
	cancelTask(t, p, reads)
	blind, _ := startOn(t, p)
	if text, isErr := p.cloneTool(blind, map[string]any{"repo": "example-org/docs-site"}); !isErr || !strings.HasPrefix(text, "moor refused forge_clone github.com/example-org/docs-site\n") || !strings.Contains(text, "Narrowest line: permissions.forge: {example-org/docs-site: [read]}") {
		t.Errorf("a task with no access on shop-web: forge_clone answered error %v, %q, want the permissions.forge lines", isErr, text)
	}
}

// cancelTask cancels the task, so the rig's one machine takes the next.
func cancelTask(t *testing.T, p *replica, id domain.TaskID) {
	t.Helper()
	svc, _ := p.tasks()
	if _, err := svc.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}
