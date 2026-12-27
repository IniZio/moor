package main

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// homeSpec are home settings with a secret, a hosts line, an etc_hosts line and a setup line.
const homeSpec = fridgeSpec + "etc_hosts:\n  api.home.test: box\nsetup: make home\n"

// onHome makes teamHome the organisation home, fetched once an hour from a server that is not there.
func onHome(c *config) { c.home = homeConfig{repo: teamHome, every: time.Hour} }

// gitHome makes teamHome the organisation home, fetched from a git server with one commit, as a push to it fetches.
func gitHome(t *testing.T) (func(*config), func(*replica)) {
	t.Helper()
	git := githometest.New(t, homePath, "fake-token-4242")
	commit, err := git.Commit("main", map[string]string{"tasks/pr-evidence.yaml": evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	opt := func(c *config) { c.home = homeConfig{repo: teamHome, every: time.Hour, gitBase: git.URL()} }
	fetch := func(p *replica) {
		p.do(signed("push", "d-home", pushBody("refs/heads/main", homePath), hookSecret)).has(t, http.StatusAccepted)
		eventually(t, "the home fetched", homeReadAt(p.app, commit))
	}
	return opt, fetch
}

// homeSecretApp is a portal whose home settings are homeSpec with a value stored for quay.
func homeSecretApp(t *testing.T) (*app, tokens) {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" }, onHome)
	a.do(put("Mia", 0, accessDoc)).has(t, http.StatusOK)
	a.saveSpec(teamHome, 0, homeSpec)
	path := "/api/repositories/github.com/" + homePath + "/spec/secrets/quay"
	a.do(req{method: http.MethodPut, path: path, person: "Mia", form: url.Values{"value": {quayValue}}}).has(t, http.StatusOK)
	return a, newTokens(a.key)
}

// tryOnHome seeds a running Try of a saved task on the home that reads it.
func tryOnHome(a *app, id string) domain.TaskID {
	try := fromSpec(seeded(id, 1, domain.Running, "Mia"), "project-map")
	try.Repo, try.ArmRun = teamHome, domain.TaskID(id)
	try.Repos = []domain.TaskRepo{{Repo: teamHome, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	a.seed(try)
	return try.ID
}

// A thread among shop-web gets nothing of the home's settings at its Box proxy: no rule for the home's host or its
// secret, and the secret's value is refused as an unknown one. A Try on the home gets both, and the value.
func TestAThreadsBoxProxyGetsNoSecretOrHostOfTheHomeAndATryOnTheHomeGetsBoth(t *testing.T) {
	t.Parallel()
	a, tk := homeSecretApp(t)
	try := tryOnHome(a, "77")
	rule := a.quayRule(tk, try)
	value := func(id domain.TaskID) reply {
		body := `{"task":"` + string(id) + `","credential":"` + rule.Credential + `"}`
		return a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint(id, domain.BoxProxy), body))
	}
	if !rule.Set || len(rulesFor(a.boxPolicy(tk, try), "download.redis.io")) != 1 {
		t.Fatalf("a Try on the home: quay rule %+v and the hosts line, want both", rule)
	}
	value(try).has(t, http.StatusOK, quayValue)
	id := threadOn(t, a, shopWeb)
	if got := repoRules(a.boxPolicy(tk, id)); len(got) != 0 {
		t.Errorf("a thread's policy has the home's rules %+v", got)
	}
	if got := value(id); got.code != http.StatusNotFound {
		t.Errorf("a thread read the home's secret: %d %s", got.code, got.body)
	}
}

// repoRules are the policy's rules that repository settings add, past the presets every Box has.
func repoRules(p wire.Policy) []wire.PolicyRule {
	return slices.DeleteFunc(slices.Clone(p.Rules), func(r wire.PolicyRule) bool { return !strings.HasPrefix(r.Name, "repo-") })
}

// readHome starts, as a person does, a task on the home that reads it.
func readHome(t *testing.T, a *app) domain.TaskID {
	t.Helper()
	_, db := a.tasks()
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	if _, err := task.New(db, systemClock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: teamHome, Prompt: "Tidy the home", By: "Mia", Forge: read}); err != nil {
		t.Fatal(err)
	}
	return id
}

// A thread among shop-web makes its Box with no etc_hosts and no setup line of the home. A task a person started on the
// home makes its Box with both.
func TestAThreadsBoxRunsNoSetupAndNoEtcHostsOfTheHomeAndAHomeTaskDoes(t *testing.T) {
	t.Parallel()
	atHome, fetch := gitHome(t)
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", atHome)
	p.withRepos()
	fetch(p)
	saveSpecs(t, p, map[domain.Repo]string{teamHome: homeSpec})
	m := enrol(t, p, "host-a")
	m.slots = 2
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	_, db := p.tasks()
	id := threadOn(t, p.app, shopWeb)
	eventually(t, "the thread running", stateIs(t, db, id, domain.Running))
	if code, got := askBox(p, id); code != http.StatusOK || got.Box != wire.BoxStarted {
		t.Fatalf("the thread's first command got %d %+v", code, got)
	}
	if got := m.host.askedSetups(); len(got) != 0 {
		t.Errorf("setups %+v, want none of the home", got)
	}
	wantBoxHosts(t, m, 1, []wire.EtcHost{})
	home := readHome(t, p.app)
	eventually(t, "the home task running", stateIs(t, db, home, domain.Running))
	if code, got := askBox(p, home); code != http.StatusOK || got.Box != wire.BoxStarted {
		t.Fatalf("the home task's first command got %d %+v", code, got)
	}
	setups := m.host.askedSetups()
	if !slices.ContainsFunc(setups, func(s runner.Setup) bool { return s.Task == string(home) && s.Line == "make home" }) {
		t.Errorf("setups %+v, want the home's line for the home task", setups)
	}
	wantBoxHosts(t, m, 2, []wire.EtcHost{{Name: "api.home.test", Addr: "box"}})
}
