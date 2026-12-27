package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
)

// With the portal wired by assemble, a mention in a channel no repository names, a home set, shows no card and starts one
// task that owns no repository of its own and holds no access, in the object form of its row, and tells its agent so.
func TestAsWiredAChannelNoRepositoryNamesStartsOneTaskWithNoAccessAndTheAgentIsToldSo(t *testing.T) {
	t.Parallel()
	p, cfg := assembledWithHome(t)
	r := newSlackRig(t)
	r.dsn = cfg.database
	db, err := store.Open(context.Background(), cfg.database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	in := func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error) {
		return domain.RepoSpec{Slack: domain.SlackKey{Channel: bothChan}}, nil
	}
	front := newSlackFront(slackSetup{
		api: r.fake.API(), appToken: func(context.Context) (string, error) { return slacktest.AppToken, nil },
		botToken: func(context.Context) (string, error) { return slacktest.BotToken, nil },
		repos:    slackRepos{allowed: p.repos.Allowed, spec: in}, events: p.events, links: db,
	})
	rep := &slackReplica{db: db, events: p.events, front: front}
	rep.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root := r.mentionAndPass(rep, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	th, found := rep.thread(t, quietChan+"/"+root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want its task started and no card asking which repository", th, found)
	}
	got, err := db.Load(context.Background(), th.Task)
	if err != nil || !got.OwnsNoRepo || !got.InThread {
		t.Fatalf("task %+v, %v, want a thread's task that owns no repository of its own", got, err)
	}
	wantNoAccess(t, got)
	wantObjectRow(t, cfg.database)
	if list, err := db.ListTasks(context.Background(), domain.TaskFilter{}); err != nil || len(list.Items) != 1 {
		t.Errorf("list %+v, %v, want the one task", list, err)
	}
	wantNoCardOrRefusal(t, r.bots())
	wantToldNoChannel(t, got.Prompt, "example-org/shop-web")
}

// wantNoAccess fails unless the thread's task holds no action on any repository.
func wantNoAccess(t *testing.T, got domain.Task) {
	t.Helper()
	for _, held := range got.Repos {
		if len(held.Actions) != 0 {
			t.Errorf("the thread holds %v on %v, want no access anywhere", held.Actions, held.Repo)
		}
	}
}

// wantNoCardOrRefusal fails when a post asks which repository or says a start was refused.
func wantNoCardOrRefusal(t *testing.T, posted []slacktest.Message) {
	t.Helper()
	for _, m := range posted {
		if strings.Contains(m.Text, askCard) || strings.Contains(strings.ToLower(m.Text), "refus") || strings.Contains(m.Text, "Not started") {
			t.Errorf("posted %q, want no card asking which repository and no refusal", m.Text)
		}
	}
}

// wantToldNoChannel fails unless the prompt holds what a thread of a channel no repository names is told, and each of
// more.
func wantToldNoChannel(t *testing.T, prompt string, more ...string) {
	t.Helper()
	for _, want := range append([]string{
		"This channel is linked to no repository, so you have no GitHub access.",
		"A person links a channel to a repository by adding the channel to that repository's settings in moor.",
		"/repositories/github.com/OWNER/NAME/spec",
	}, more...) {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt %q lacks %q", prompt, want)
		}
	}
}

// threadNoChannel starts, as a Slack thread whose channel no repository names does, a task on the home that owns no
// repository, the home's settings giving prompts access.
func threadNoChannel(t *testing.T, a *app) domain.TaskID {
	t.Helper()
	_, db := a.tasks()
	specs := repospec.New(db, repoSpecParser{}, systemClock{}, nil, nil, "")
	svc := task.New(db, systemClock{}, task.Config{PromptForge: specs.PromptForge})
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: teamHome, Prompt: "Look around", By: "Mia", RepoDefault: true, OwnsNoRepo: true, Known: []domain.Repo{shopWeb}, InThread: true}); err != nil {
		t.Fatal(err)
	}
	return id
}

// A thread of a channel no repository names gets nothing of the home though its settings give prompts read: no grant on
// the home or shop-web, no rule of the home's hosts or secret at its Box proxy, the secret's value refused as an unknown
// one, and forge_clone of shop-web refused as any task with no read of it is.
func TestAThreadOfAChannelNoRepositoryNamesGetsNothingOfTheHomeAndCloneIsRefused(t *testing.T) {
	t.Parallel()
	p := threadCloneRig(t)
	a := p.app
	a.saveSpec(teamHome, 0, homeSpec)
	a.do(req{method: http.MethodPut, path: "/api/repositories/github.com/" + homePath + "/spec/secrets/quay", person: "Mia", form: url.Values{"value": {quayValue}}}).has(t, http.StatusOK)
	tk := newTokens(a.key)
	rule := a.quayRule(tk, tryOnHome(a, "77"))
	id := threadNoChannel(t, a)
	_, db := p.tasks()
	got, err := db.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OwnsNoRepo || len(got.Grant(teamHome)) != 0 || len(got.Grant(shopWeb)) != 0 {
		t.Errorf("the thread owns none %v and holds %+v, want no access on the home or shop-web", got.OwnsNoRepo, got.Repos)
	}
	policy := a.boxPolicy(tk, id)
	if rules := repoRules(policy); len(rules) != 0 || len(rulesFor(policy, "download.redis.io")) != 0 {
		t.Errorf("the thread's policy has the home's rules %+v", rules)
	}
	if v := quayValueOf(a, tk, id, rule); v.code != http.StatusNotFound || strings.Contains(v.body, quayValue) {
		t.Errorf("the thread read the home's secret: %d %s", v.code, v.body)
	}
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	want := domain.ForgeRefusal(shopWeb, got.SpecRef(), "forge_clone", shopWeb.String(), false)
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/shop-web"}); !isErr || text != want {
		t.Errorf("forge_clone shop-web: error %v, %q, want %q", isErr, text, want)
	}
}
