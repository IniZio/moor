package main

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// homeSettingsApp is a portal whose home settings are spec with a value stored for quay.
func homeSettingsApp(t *testing.T, spec string) (*app, tokens) {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" }, onHome)
	a.do(put("Mia", 0, accessDoc)).has(t, http.StatusOK)
	a.saveSpec(teamHome, 0, spec)
	path := "/api/repositories/github.com/" + homePath + "/spec/secrets/quay"
	a.do(req{method: http.MethodPut, path: path, person: "Mia", form: url.Values{"value": {quayValue}}}).has(t, http.StatusOK)
	return a, newTokens(a.key)
}

// startOnHome starts in on the home as a person or a Slack mention does, the repository settings giving prompts access.
func startOnHome(t *testing.T, a *app, in task.StartInput) domain.TaskID {
	t.Helper()
	_, db := a.tasks()
	specs := repospec.New(db, repoSpecParser{}, systemClock{}, nil, nil, "")
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in.ID, in.Repo, in.By, in.Prompt = id, teamHome, "Mia", "Look around"
	if _, err := task.New(db, systemClock{}, task.Config{PromptForge: specs.PromptForge}).StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	return id
}

// quayValueOf is what the task's Box proxy answers for the quay secret, whose credential name rule gives.
func quayValueOf(a *app, tk tokens, id domain.TaskID, rule wire.PolicyRule) reply {
	body := `{"task":"` + string(id) + `","credential":"` + rule.Credential + `"}`
	return a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint(id, domain.BoxProxy), body))
}

// The reviewer's case: a thread in a channel that names the home and shop-web holds read on the home's code, as the
// home's settings give prompts read by default, and none of the home's settings. Its Box proxy has no rule of the home's
// hosts or secrets and refuses the secret's value.
func TestAThreadAmongTheHomeReadsTheHomesCodeAndGetsNoneOfItsSettings(t *testing.T) {
	t.Parallel()
	a, tk := homeSettingsApp(t, homeSpec)
	rule := a.quayRule(tk, tryOnHome(a, "77"))
	id := threadOn(t, a, teamHome, shopWeb)
	_, db := a.tasks()
	got, err := db.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if read := got.Grant(teamHome); !slices.Equal(read, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("the thread holds %v on the home, want read on its code", read)
	}
	p := a.boxPolicy(tk, id)
	if rules := repoRules(p); len(rules) != 0 || len(rulesFor(p, "download.redis.io")) != 0 {
		t.Errorf("the thread's policy has the home's rules %+v", rules)
	}
	if v := quayValueOf(a, tk, id, rule); v.code != http.StatusNotFound || strings.Contains(v.body, quayValue) {
		t.Errorf("the thread read the home's secret: %d %s", v.code, v.body)
	}
}

// A task on the home that is no thread with no repository of its own keeps the home's settings, as on develop: a
// person's task with no access, a Slack thread whose channel names only the home whose settings give prompts none, a
// Try and a saved task's run.
func TestATaskOnTheHomeThatIsNoThreadKeepsTheHomesSettings(t *testing.T) {
	t.Parallel()
	a, tk := homeSettingsApp(t, homeSpec+promptsNone)
	try := tryOnHome(a, "77")
	rule := a.quayRule(tk, try)
	saved := fromSpec(seeded("78", 2, domain.Running, "Mia"), "project-map")
	saved.Repo = teamHome
	saved.Repos = []domain.TaskRepo{{Repo: teamHome, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	a.seed(saved)
	cases := map[string]domain.TaskID{
		"a person's task with no access":      startOnHome(t, a, task.StartInput{}),
		"a Slack thread naming only the home": startOnHome(t, a, task.StartInput{RepoDefault: true}),
		"a Try":                               try,
		"a saved task's run":                  saved.ID,
	}
	for name, id := range cases {
		if v := quayValueOf(a, tk, id, rule); v.code != http.StatusOK || !strings.Contains(v.body, quayValue) {
			t.Errorf("%s: the home's secret %d %s, want its value", name, v.code, v.body)
		}
		if p := a.boxPolicy(tk, id); len(rulesFor(p, "download.redis.io")) != 1 {
			t.Errorf("%s: no rule of the home's hosts line", name)
		}
	}
}

// A thread among the home and shop-web makes its Box with no setup line, no etc_hosts and no warm state of the home,
// though it reads the home's code.
func TestAThreadAmongTheHomeRunsNoSetupEtcHostsOrWarmStateOfTheHome(t *testing.T) {
	t.Parallel()
	atHome, fetch := gitHome(t)
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", atHome)
	p.withRepos()
	fetch(p)
	saveSpecs(t, p, map[domain.Repo]string{teamHome: homeSpec})
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	_, db := p.tasks()
	id := threadOn(t, p.app, teamHome, shopWeb)
	eventually(t, "the thread running", stateIs(t, db, id, domain.Running))
	if code, got := askBox(p, id); code != http.StatusOK || got.Box != wire.BoxStarted {
		t.Fatalf("the thread's first command got %d %+v", code, got)
	}
	if got := m.host.askedSetups(); len(got) != 0 {
		t.Errorf("setups %+v, want none of the home", got)
	}
	wantBoxHosts(t, m, 1, []wire.EtcHost{})
	if got := notesOf(t, p, id, domain.PhaseWarm); len(got) == 0 || !strings.Contains(got[len(got)-1], domain.ColdNoRepo) {
		t.Errorf("warm notes %q, want a cold start since the thread has no repository of its own", got)
	}
}
