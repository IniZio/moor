package main

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// againRig is a portal whose home settings hold a secret, a hosts line and a setup line, and a thread among shop-web
// that the thread row holds, ended as a task is that a person pressed End on.
type againRig struct {
	a    *app
	tk   tokens
	rule wire.PolicyRule
	svc  *task.Service
	key  domain.ThreadKey
	id   domain.TaskID
}

func newAgainRig(t *testing.T) *againRig {
	t.Helper()
	a, tk := homeSecretApp(t)
	a.do(ownKeyReq(http.MethodPut, "Mia", "anthropic", firstSecret)).has(t, http.StatusOK)
	r := &againRig{a: a, tk: tk, rule: a.quayRule(tk, tryOnHome(a, "77")), key: domain.ThreadKey{Surface: "slack", Ref: "C1/1.1"}}
	_, db := a.tasks()
	specs := repospec.New(db, repoSpecParser{}, systemClock{}, nil, nil, "")
	r.svc = task.New(db, systemClock{}, task.Config{PromptForge: specs.PromptForge, KeepWindow: time.Hour})
	r.id = threadOn(t, a, shopWeb)
	ctx := context.Background()
	if ok, err := db.OpenThread(ctx, r.key, domain.Thread{StartedBy: "Mia", Line: &domain.MessageData{}}, time.Now()); err != nil || !ok {
		t.Fatalf("open the thread: %v %v", ok, err)
	}
	if ok, err := db.StartThread(ctx, r.key, r.id); err != nil || !ok {
		t.Fatalf("start the thread: %v %v", ok, err)
	}
	return r
}

// ended makes the thread's task done at at, keeping its containers until keep.
func (r *againRig) ended(t *testing.T, at time.Time, keep time.Time) {
	t.Helper()
	db := r.a.store()
	got, err := db.Load(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	got.State, got.EndedAt, got.KeepUntil, got.Runner, got.Run = domain.Done, at, keep, "r1", 1
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: got}); err != nil {
		t.Fatal(err)
	}
}

// wantThreadKind fails unless task id is a thread's task still: it owns no repository, holds what it held, reaches
// shop-web by read and nothing of the home's settings at its Box proxy.
func (r *againRig) wantThreadKind(t *testing.T, id domain.TaskID, what string) {
	t.Helper()
	db := r.a.store()
	got, err := db.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	was, err := db.Load(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OwnsNoRepo || !got.InThread || !reflect.DeepEqual(got.Repos, was.Repos) || !slices.Equal(got.Grant(shopWeb), []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("%s: owns no repo %v, in thread %v, holds %+v, want the thread's kind holding %+v", what, got.OwnsNoRepo, got.InThread, got.Repos, was.Repos)
	}
	p := r.a.boxPolicy(r.tk, id)
	if rules := repoRules(p); len(rules) != 0 || len(rulesFor(p, "download.redis.io")) != 0 {
		t.Errorf("%s: the Box proxy has the home's rules %+v", what, rules)
	}
	body := `{"task":"` + string(id) + `","credential":"` + r.rule.Credential + `"}`
	if v := r.a.do(asProxy(http.MethodPost, "/internal/credentials/value", r.tk.mint(id, domain.BoxProxy), body)); v.code != http.StatusNotFound || strings.Contains(v.body, quayValue) {
		t.Errorf("%s: the home's secret answered %d %s, want 404", what, v.code, v.body)
	}
}

var startedNumber = regexp.MustCompile(`Started task #(\w+)`)

// A retried thread is a thread's task again: it owns no repository, holds what the thread held, takes the thread over,
// and its Box proxy answers 404 for the home's secret and has no rule of the home's hosts.
func TestARetriedThreadIsAThreadsTaskAgainAndGetsNoSettingsOfTheHome(t *testing.T) {
	t.Parallel()
	r := newAgainRig(t)
	r.ended(t, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
	got := r.a.do(hx(req{method: http.MethodPost, path: "/api/tasks/" + string(r.id) + "/retry", person: "Mia", form: url.Values{}}))
	got.has(t, http.StatusOK, "Started task #")
	again := domain.TaskID(startedNumber.FindStringSubmatch(got.body)[1])
	r.wantThreadKind(t, again, "the retry")
	th, found, err := r.a.store().Thread(context.Background(), r.key)
	if err != nil || !found || th.Task != again {
		t.Errorf("the thread holds task %q (%v, %v), want the retry %s", th.Task, found, err, again)
	}
}

// A message to a thread's task whose containers are gone reopens that task, which is still a thread's task.
func TestAReopenedThreadStillGetsNoSettingsOfTheHome(t *testing.T) {
	t.Parallel()
	r := newAgainRig(t)
	r.ended(t, time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour))
	line := domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "and the footer", Source: domain.SourceTyped, ID: "slack-d9"}
	if _, err := r.svc.Hear(context.Background(), r.id, line); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.a.store().Load(context.Background(), r.id); got.State != domain.Queued {
		t.Fatalf("the message left the task %s, want queued again", got.State)
	}
	r.wantThreadKind(t, r.id, "the reopened task")
}

// A message to a done thread's task that keeps its containers goes into its session, and the agent's turn runs the task
// again, still a thread's task.
func TestAWokenThreadStillGetsNoSettingsOfTheHome(t *testing.T) {
	t.Parallel()
	r := newAgainRig(t)
	r.ended(t, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
	line := domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "and the footer", Source: domain.SourceTyped, ID: "slack-d9"}
	if _, err := r.svc.Hear(context.Background(), r.id, line); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Report(context.Background(), r.id, task.Report{Kind: task.Working, Run: 1, Runner: "r1"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.a.store().Load(context.Background(), r.id); got.State != domain.Running {
		t.Fatalf("the agent's turn left the task %s, want running", got.State)
	}
	r.wantThreadKind(t, r.id, "the woken task")
}

// A task started on shop-web by name, as the new-task form and the person's task_start do, is an ordinary task on
// shop-web even while a thread among shop-web exists: it owns shop-web and is no thread's task. The agent's own
// task_start starts a saved task's event task, never a thread's.
func TestATaskStartedOnShopWebByNameIsOrdinary(t *testing.T) {
	t.Parallel()
	r := newAgainRig(t)
	in := task.StartInput{ID: "9", Repo: shopWeb, Prompt: "Upgrade Node", By: "Mia", RepoDefault: true}
	out, err := r.svc.StartByPerson(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Task; got.OwnsNoRepo || got.InThread || got.Repo != shopWeb {
		t.Errorf("a task started on shop-web: repo %v, owns no repo %v, in thread %v", got.Repo, got.OwnsNoRepo, got.InThread)
	}
}

// A retried thread among shop-web makes its Box with no etc_hosts and no setup line of the home, as the thread did.
func TestARetriedThreadsBoxRunsNoSetupAndNoEtcHostsOfTheHome(t *testing.T) {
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
	holdThread(t, db, domain.ThreadKey{Surface: "slack", Ref: "C1/1.1"}, id)
	eventually(t, "the thread running", stateIs(t, db, id, domain.Running))
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the thread done", stateIs(t, db, id, domain.Done))
	got := p.do(hx(req{method: http.MethodPost, path: "/api/tasks/" + string(id) + "/retry", person: "Mia", form: url.Values{}}))
	got.has(t, http.StatusOK, "Started task #")
	again := domain.TaskID(startedNumber.FindStringSubmatch(got.body)[1])
	eventually(t, "the retry running", stateIs(t, db, again, domain.Running))
	if code, box := askBox(p, again); code != http.StatusOK || box.Box != wire.BoxStarted {
		t.Fatalf("the retry's first command got %d %+v", code, box)
	}
	for _, s := range m.host.askedSetups() {
		if s.Line == "make home" {
			t.Errorf("setup %+v, want none of the home", s)
		}
	}
	wantBoxHosts(t, m, 1, []wire.EtcHost{})
}
