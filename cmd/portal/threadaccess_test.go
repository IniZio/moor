package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// promptsNone are repository settings that give prompts no access.
const promptsNone = "prompts:\n  permissions:\n    forge:\n      \".\": []\n"

// threadOn starts, as a Slack thread with no repository of its own does, a task on the home among repos.
func threadOn(t *testing.T, a *app, repos ...domain.Repo) domain.TaskID {
	t.Helper()
	_, db := a.tasks()
	specs := repospec.New(db, repoSpecParser{}, systemClock{}, nil, nil, "")
	svc := task.New(db, systemClock{}, task.Config{PromptForge: specs.PromptForge})
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: teamHome, Prompt: "Look around", By: "Mia", RepoDefault: true, OwnsNoRepo: true, Among: repos, InThread: true}); err != nil {
		t.Fatal(err)
	}
	return id
}

func grantOn(p wire.Policy, r domain.Repo) []string {
	for _, g := range p.APIGrants {
		if strings.EqualFold(g.Path, string(r.Path)) {
			return g.Actions
		}
	}
	return nil
}

// A thread among shop-web, whose settings give prompts read by default and read shop-lib, and shop-tools, whose
// settings give prompts none, holds read on shop-web and nothing else: no write or push there, no token or API path on
// shop-tools, shop-lib (shop-web's read list) or a repository the channel does not name. A task on the home that a
// Try or any other start makes gains nothing from it.
func TestAThreadHoldsTheUnionOfWhatEachChannelRepositoryGivesPromptsAndNoMore(t *testing.T) {
	t.Parallel()
	r := specReadRig(t)
	r.allow(string(teamHome.Path))
	r.declare(string(teamHome.Path), shopDefault)
	if _, err := r.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopTools, Text: promptsNone, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	id := threadOn(t, r.app, shopWeb, shopTools)
	wantPolicyReadsShopWebAlone(t, r.boxPolicy(t, id))
	wantTokenReadsShopWebAlone(t, r, id)
	try := fromSpec(seeded("77", 1, domain.Running, "Mia"), "project-map")
	try.Repo = teamHome
	try.Repos = []domain.TaskRepo{{Repo: teamHome, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	r.seed(try)
	if tp := r.boxPolicy(t, try.ID); grantOn(tp, shopWeb) != nil || hasRepo(tp.Allowed, shopWeb) {
		t.Errorf("another task on the home reaches shop-web: API %v, allowed %v", grantOn(tp, shopWeb), tp.Allowed)
	}
}

// wantPolicyReadsShopWebAlone checks a thread's Box policy: read on shop-web, no push, and no grant on the home,
// shop-tools, shop-lib or vault.
func wantPolicyReadsShopWebAlone(t *testing.T, p wire.Policy) {
	t.Helper()
	if got := grantOn(p, shopWeb); !slices.Equal(got, []string{"read"}) || !hasRepo(p.Allowed, shopWeb) {
		t.Errorf("shop-web: API %v, allowed %v, want read and a git fetch", got, p.Allowed)
	}
	vault := domain.Repo{Host: "github.com", Path: "example-org/vault"}
	if grantOn(p, teamHome) != nil || p.Ungranted == nil || hasRepo(p.Ungranted.Granted, teamHome) {
		t.Errorf("the home is granted: API %v, ungranted %+v", grantOn(p, teamHome), p.Ungranted)
	}
	for _, no := range []domain.Repo{shopTools, shopLib, vault} {
		if grantOn(p, no) != nil || hasRepo(p.Allowed, no) || (p.Ungranted != nil && hasRepo(p.Ungranted.Granted, no)) {
			t.Errorf("%s reached: API %v, allowed %v, ungranted %+v", no.Path, grantOn(p, no), p.Allowed, p.Ungranted)
		}
	}
	if len(p.Pushes) != 0 {
		t.Errorf("pushes %+v, want none: a write to shop-web is refused at the proxy", p.Pushes)
	}
}

// wantTokenReadsShopWebAlone checks the tokens a thread's proxy gets: read on shop-web alone, none for the others.
func wantTokenReadsShopWebAlone(t *testing.T, r *hookRig, id domain.TaskID) {
	t.Helper()
	r.value(id, `{"task":"`+string(id)+`","credential":"github","repository":"example-org/shop-web"}`).has(t, http.StatusOK, "fake-token")
	if repos, perms := r.lastToken(t); !readsAlone(repos, perms, "shop-web") {
		t.Errorf("the token for shop-web asks %v on %v, want read on shop-web alone", perms, repos)
	}
	for _, name := range []string{"shop-tools", "shop-lib", "vault"} {
		r.value(id, `{"task":"`+string(id)+`","credential":"github","repository":"example-org/`+name+`"}`)
		if asked := r.tokensFor(name); len(asked) != 0 {
			t.Errorf("a token for %s: %+v", name, asked)
		}
	}
}

// threadCloneRig is a portal with one machine whose App is installed on the home, shop-web, docs-site and ui-kit, whose
// shop-web settings read docs-site, and whose ui-kit settings give prompts none.
func threadCloneRig(t *testing.T) *replica {
	t.Helper()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, string(teamHome.Path), string(shopWeb.Path), "example-org/docs-site", string(uiKit.Path))
	fake.SetTree(string(shopWeb.Path), githubtest.Tree{Commit: shopDefault})
	fake.SetTree(string(teamHome.Path), githubtest.Tree{Commit: shopDefault})
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL())+readGit)).has(t, http.StatusOK)
	_, db := p.tasks()
	for repo, text := range map[domain.Repo]string{shopWeb: "read:\n  - github.com/example-org/docs-site\n", uiKit: promptsNone} {
		if _, err := db.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Text: text, By: "Mia", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p
}

// forge_clone checks shop-web out for a thread among shop-web and ui-kit, and refuses ui-kit, whose settings give
// prompts none, and docs-site, which only shop-web's read list names, with the refusal any task gets.
func TestForgeCloneOfAThreadChecksOutAChannelRepositoryAndRefusesTheRest(t *testing.T) {
	t.Parallel()
	p := threadCloneRig(t)
	id := threadOn(t, p.app, shopWeb, uiKit)
	_, db := p.tasks()
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	want := "github.com/example-org/shop-web is checked out at /workspace/shop-web at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/shop-web"}); isErr || text != want {
		t.Errorf("forge_clone shop-web: error %v, %q, want %q", isErr, text, want)
	}
	tk, err := db.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs-site"}
	for _, no := range []domain.Repo{uiKit, docs} {
		lines := domain.ForgeRefusal(no, tk.SpecRef(), "forge_clone", no.String(), false)
		if text, isErr := p.cloneTool(id, map[string]any{"repo": no.String()}); !isErr || text != lines {
			t.Errorf("forge_clone %s: error %v, %q, want %q", no.Path, isErr, text, lines)
		}
	}
}
