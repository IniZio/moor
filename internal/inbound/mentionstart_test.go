package inbound_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// linked links kai's GitHub account, user 4242, to mia.
func (w *mentionWorld) linked() { w.people[domain.SurfaceGitHub+"/4242"] = "mia" }

func (w *mentionWorld) only(t *testing.T) domain.Task {
	t.Helper()
	tasks := w.Tasks()
	if len(tasks) != 1 {
		t.Fatalf("%d tasks, want 1: %+v", len(tasks), tasks)
	}
	return tasks[0]
}

const waitMark = "(comment 7 by GitHub user 4242)"

func TestAMentionOnAPullRequestNoTaskOwnsStartsOnTheCommentersKey(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.linked()
	in := mention("d1", 7, "why does checkout fail on this branch?")
	res := w.receive(in)
	got := w.only(t)
	said := in.Comment.Heard("github")
	said.Text = "why does checkout fail on this branch?"
	if got.StartedBy != "mia" || w.threadTask(90) != got.ID || got.Prompt != said.Line() || got.Ref != "refs/pull/90/head" {
		t.Fatalf("task %+v, want mia's on #90's head with the comment's line as its prompt", got)
	}
	if holder, ok := got.KeyHolder(); !ok || holder != "mia" {
		t.Errorf("the task runs on %q's key (%v), want mia's own", holder, ok)
	}
	if res.Outcome != "started task "+string(got.ID) || len(res.Tasks) != 1 || res.Card != domain.CardStarted || w.events["d1"].Outcome != res.Outcome {
		t.Errorf("result %+v, stored %q; want the start", res, w.events["d1"].Outcome)
	}
	lines := w.messages(got.ID)
	if len(lines) != 1 || lines[0].Held != "" || lines[0].ID != "github-comment-7" || lines[0].Origin == nil || lines[0].Origin.URL != in.Comment.URL {
		t.Fatalf("message rows %+v, want the comment once, typed with the prompt", lines)
	}
	if held := domain.LinesOwed(w.Events(got.ID)); len(held) != 0 || len(w.handed) != 0 {
		t.Errorf("owed %+v, handed %+v; want the line to go in once, as the prompt", held, w.handed)
	}
}

func TestTheSecondMentionInTheThreadReachesThatTask(t *testing.T) {
	for name, in := range map[string]func(string, int64, string) domain.Inbound{
		"pull request": mention,
		"issue":        func(d string, c int64, text string) domain.Inbound { return onIssue(mention(d, c, text), 40) },
	} {
		w := newMentionWorld(t, mentionCfg)
		w.linked()
		w.receive(in("d1", 7, "why does checkout fail?"))
		first := w.only(t)
		res := w.receive(in("d2", 8, "and on main?"))
		if res.Outcome != "passed to task "+string(first.ID) || len(w.Tasks()) != 1 {
			t.Errorf("%s: the second mention: %+v, %d tasks; want it passed to %s", name, res, len(w.Tasks()), first.ID)
		}
		if lines := w.messages(first.ID); len(lines) != 2 || lines[1].ID != "github-comment-8" {
			t.Errorf("%s: message rows %+v, want both comments", name, lines)
		}
	}
}

func TestAnUnconnectedMentionWaitsAndStartsNothing(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	in := onIssue(mention("d1", 7, "why does checkout fail?"), 40)
	res := w.receive(in)
	const want = "waiting: kai's GitHub account is not connected to moor " + waitMark
	if res.Outcome != want || res.Card != domain.CardConnect || w.events["d1"].Outcome != want || len(w.Tasks()) != 0 {
		t.Fatalf("result %+v, stored %q, %d tasks; want %q and nothing started", res, w.events["d1"].Outcome, len(w.Tasks()), want)
	}
	if again := w.resume(*in.Comment); again.Reason != domain.StartNotConnected || w.events["d1"].Outcome != want || len(w.Tasks()) != 0 || len(w.threads) != 0 {
		t.Fatalf("a resume before kai connected: %+v, %d tasks, threads %+v; want it refused as not connected, still waiting, holding no thread", again, len(w.Tasks()), w.threads)
	}
	w.linked()
	started := w.resume(*in.Comment)
	got := w.only(t)
	if started.Outcome != "started task "+string(got.ID) || started.Delivery != "d1" || got.StartedBy != "mia" || w.threadTask(40) != got.ID || got.Ref != "" {
		t.Fatalf("the resume after connecting: %+v, task %+v; want mia's task on #40's default branch", started, got)
	}
	if w.events["d1"].Outcome != started.Outcome {
		t.Errorf("the delivery is stored as %q, want %q", w.events["d1"].Outcome, started.Outcome)
	}
	if twice := w.resume(*in.Comment); len(w.Tasks()) != 1 || len(twice.Tasks) != 0 {
		t.Errorf("a second resume: %+v, %d tasks; want nothing more", twice, len(w.Tasks()))
	}
}

// resume has mia ask to start the mention waiting on c, which GitHub has as c now.
func (w *mentionWorld) resume(c domain.Comment) domain.InboundResult {
	w.t.Helper()
	w.comments[c.ID] = c
	return w.resumeAs("mia", c.ID)
}

func (w *mentionWorld) resumeAs(by domain.Person, id int64) domain.InboundResult {
	w.t.Helper()
	res, err := w.svc.Resume(context.Background(), by, "github", shop, id)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Logf("resume of comment %d by %s: %+v", id, by, res)
	return res
}

func (w *mentionWorld) Comment(_ context.Context, _ domain.Repo, id int64) (domain.Comment, bool, error) {
	c, ok := w.comments[id]
	return c, ok, nil
}

func TestAMentionByAPersonWithNoAgentKeyStartsNothingUntilANewMention(t *testing.T) {
	cfg := mentionCfg
	hasKey := false
	cfg.OwnKey = func(_ context.Context, who domain.Person, harness string) error {
		if hasKey {
			return nil
		}
		return &domain.MissingKeyError{Agent: "grok", Key: "grok"}
	}
	w := newMentionWorld(t, cfg)
	w.linked()
	res := w.receive(mention("d1", 7, "why does checkout fail?"))
	const want = "not started: grok needs your own key " + waitMark
	if res.Outcome != want || res.Card != domain.CardNotStarted || len(w.Tasks()) != 0 {
		t.Fatalf("result %+v, %d tasks; want %q and nothing started", res, len(w.Tasks()), want)
	}
	hasKey = true
	if again := w.receive(mention("d2", 8, "try again")); !strings.HasPrefix(again.Outcome, "started task ") || len(w.Tasks()) != 1 {
		t.Fatalf("a new mention once mia has a key: %+v, %d tasks", again, len(w.Tasks()))
	}
}

func TestAStartAdmitRefusesStoresTheRefusalAndMakesNothing(t *testing.T) {
	cfg := mentionCfg
	cfg.Admit = func(context.Context, domain.Repo) error {
		return &domain.StartRefusedError{Reason: "the submodule vendor/ui is in no repository the app covers"}
	}
	w := newMentionWorld(t, cfg)
	w.linked()
	res := w.receive(mention("d1", 7, "why does checkout fail?"))
	refusal := (&domain.StartRefusedError{Reason: "the submodule vendor/ui is in no repository the app covers"}).Error()
	if res.Outcome != "not started: "+refusal+" "+waitMark || res.Card != domain.CardNotStarted {
		t.Fatalf("result %+v, want the refusal sentence stored", res)
	}
	if len(w.Tasks()) != 0 {
		t.Fatalf("%d tasks after a refused start, want none", len(w.Tasks()))
	}
}

func TestAForkPullRequestStartChecksOutTheDefaultBranch(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.linked()
	w.heads[90] = domain.PullHead{Ref: "refs/pull/90/head", Commit: "f0f0", Fork: true}
	w.receive(mention("d1", 7, "review the change"))
	if got := w.only(t); got.Ref != "" || got.Commit != "" {
		t.Fatalf("a fork pull request whose author cannot write checks out %q at %q, want the default branch", got.Ref, got.Commit)
	}
}

func TestACommentThatBeginsWithASavedTasksNameStartsThatSavedTask(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.linked()
	w.specs = []domain.SpecFile{{File: "tasks/regression.yaml", Spec: regressionSpec(domain.On{WorkflowDispatch: &domain.DispatchOn{}}), Version: 1}}
	res := w.receive(onIssue(mention("d1", 7, "regression check, only the login cases"), 40))
	got := w.only(t)
	if got.Spec == nil || got.Spec.Name != "Regression check" || got.StartedBy != "mia" || w.threadTask(40) != got.ID || res.Card != domain.CardStarted {
		t.Fatalf("task %+v (%+v), want mia's Regression check on #40", got, res)
	}
	held := domain.LinesOwed(w.Events(got.ID))
	if len(held) != 1 || held[0].ID != "github-comment-7" || !strings.HasSuffix(held[0].Text, "\n\nonly the login cases") || held[0].Waits != domain.HeldStart {
		t.Fatalf("owed %+v, want the rest of the comment as the first message, held for the start", held)
	}
	w2 := newMentionWorld(t, mentionCfg)
	w2.linked()
	w2.specs = w.specs
	w2.receive(onIssue(mention("d1", 7, "Regression checks keep failing, why?"), 40))
	if got := w2.only(t); got.Spec != nil {
		t.Fatalf("a comment whose first word only begins a name started %+v, want a prompt", got.Spec)
	}
}

// kenWrote is a mention on #90 by ria, GitHub user 5151, whom moor links to ken.
func kenWrote(w *mentionWorld, delivery string, comment int64, text string) domain.Inbound {
	w.people[domain.SurfaceGitHub+"/5151"] = "ken"
	in := mention(delivery, comment, text)
	in.Comment.AuthorID, in.Comment.Author = 5151, "ria"
	return in
}

// A redelivery answers with the card its first delivery asked for, so a card a crash lost is posted then; a mention that
// reached a task asks for none.
func TestARedeliveredMentionAsksForTheCardItsFirstDeliveryDid(t *testing.T) {
	cfg := mentionCfg
	cfg.OwnKey = func(_ context.Context, who domain.Person, _ string) error {
		if who == "ken" {
			return &domain.MissingKeyError{Agent: "grok", Key: "grok"}
		}
		return nil
	}
	w := newMentionWorld(t, cfg)
	cases := []struct {
		in   domain.Inbound
		link bool
		want domain.StartCard
	}{
		{onIssue(mention("d1", 7, "why?"), 40), false, domain.CardConnect},
		{kenWrote(w, "d2", 8, "why?"), false, domain.CardNotStarted},
		{mention("d3", 9, "why?"), true, domain.CardStarted},
		{mention("d4", 10, "and on main?"), true, domain.CardNone},
	}
	for _, c := range cases {
		if c.link {
			w.linked()
		}
		first := w.receive(c.in)
		again := w.receive(c.in)
		if first.Card != c.want || !again.Duplicate || again.Card != c.want || again.Outcome != first.Outcome {
			t.Errorf("%s: first %+v, redelivered %+v; want card %d both times", c.in.DeliveryID, first, again, c.want)
		}
	}
}

// A thread whose start moor refused keeps its row with no task, and the next linked writer's mention starts the task on
// their own key, not the first writer's.
func TestAThreadWhoseStartWasRefusedStartsOnTheNextWritersKey(t *testing.T) {
	cfg := mentionCfg
	cfg.OwnKey = func(_ context.Context, who domain.Person, _ string) error {
		if who == "mia" {
			return &domain.MissingKeyError{Agent: "grok", Key: "grok"}
		}
		return nil
	}
	w := newMentionWorld(t, cfg)
	w.linked()
	if res := w.receive(mention("d1", 7, "why does checkout fail?")); res.Card != domain.CardNotStarted {
		t.Fatalf("mia's mention with no key: %+v, want not started", res)
	}
	k := mention("d1", 7, "").Comment.ThreadKey("github")
	if th, ok := w.threads[k]; !ok || th.Task != "" || th.Line.Text != "" {
		t.Fatalf("thread %+v (%v) after the refused start, want its row with no task and no text", th, ok)
	}
	res := w.receive(kenWrote(w, "d2", 8, "why does checkout fail?"))
	got := w.only(t)
	if res.Card != domain.CardStarted || got.StartedBy != "ken" || w.threadTask(90) != got.ID {
		t.Fatalf("ria's mention: %+v, task %+v; want ken's task on the thread", res, got)
	}
}

// A mention waiting for its writer to connect holds no thread: the next writer's mention starts the task, and the
// waiting one, once its writer connected, reaches that task.
func TestAWaitingMentionLeavesTheThreadToTheNextWriter(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	waiting := mention("d1", 7, "why does checkout fail?")
	w.receive(waiting)
	started := w.receive(kenWrote(w, "d2", 8, "look at the cart"))
	got := w.only(t)
	if started.Card != domain.CardStarted || got.StartedBy != "ken" {
		t.Fatalf("ria's mention after kai's waiting one: %+v, task %+v; want ken's task", started, got)
	}
	w.linked()
	res := w.resume(*waiting.Comment)
	if res.Outcome != "passed to task "+string(got.ID) || len(w.Tasks()) != 1 || res.Delivery != "d1" {
		t.Fatalf("kai's resume once connected: %+v, %d tasks; want d1 passed to ken's task", res, len(w.Tasks()))
	}
}

// A start whose thread another transaction gave its own task at the same instant is rolled back, and the mention routed
// again reaches that task.
func TestAStartThatLosesItsThreadRoutesAgainToTheTaskThatWon(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.linked()
	w.running("t1")
	in := mention("d1", 7, "why does checkout fail?")
	w.wins[in.Comment.ThreadKey("github")] = "t1"
	res := w.receive(in)
	if res.Outcome != "passed to task t1" || res.Card != domain.CardNone || w.threadTask(90) != "t1" {
		t.Fatalf("result %+v, thread task %q; want the mention passed to t1, which won the thread", res, w.threadTask(90))
	}
	if lines := w.messages("t1"); len(lines) != 1 || lines[0].ID != "github-comment-7" {
		t.Fatalf("t1's message rows %+v, want the comment once", lines)
	}
}
