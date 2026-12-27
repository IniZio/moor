package inbound_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

type mentionWorld struct {
	*tasktest.Memory
	t      *testing.T
	clock  *tasktest.Clock
	tasks  *task.Service
	svc    *inbound.Service
	events map[string]domain.InboundEvent
	pulls  map[int]domain.TaskID
	handed []domain.MessageData
	people map[string]domain.Person
	heads  map[int]domain.PullHead
	// threads are the rows of the threads table, by key. wins gives a thread to the task another transaction started at
	// the instant this one's start gives it its own, once.
	threads map[domain.ThreadKey]domain.Thread
	wins    map[domain.ThreadKey]domain.TaskID
	won     map[domain.ThreadKey]domain.Thread
	specs   []domain.SpecFile
	next    int
	// comments are the comments as GitHub has them now, by id.
	comments map[int64]domain.Comment
}

var mentionCfg = task.Config{TimeLimit: time.Hour, KeepWindow: 24 * time.Hour}

func newMentionWorld(t *testing.T, cfg task.Config) *mentionWorld {
	t.Helper()
	w := &mentionWorld{
		Memory: tasktest.NewMemory(), t: t, clock: tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)), events: map[string]domain.InboundEvent{}, pulls: map[int]domain.TaskID{},
		people: map[string]domain.Person{}, comments: map[int64]domain.Comment{}, heads: map[int]domain.PullHead{}, threads: map[domain.ThreadKey]domain.Thread{}, wins: map[domain.ThreadKey]domain.TaskID{}, won: map[domain.ThreadKey]domain.Thread{},
	}
	w.tasks = task.New(w.Memory, w.clock, cfg)
	w.svc = inbound.New(inbound.Deps{Store: w, Numbers: w, Specs: w, Allowed: w, Branches: w, Pulls: w, People: w, Comments: w, Threads: w, Clock: w.clock, Config: cfg, Hands: w})
	return w
}

// InTx rolls back the deliveries and the threads when fn fails, as the database does. A task fn saved stays.
func (w *mentionWorld) InTx(_ context.Context, fn func(inbound.Tx) error) error {
	events, threads := maps.Clone(w.events), maps.Clone(w.threads)
	err := fn(w)
	if err != nil {
		w.events, w.threads = events, threads
		maps.Copy(w.threads, w.won)
	}
	clear(w.won)
	return err
}

func (w *mentionWorld) NextTaskID(context.Context) (domain.TaskID, error) {
	w.next++
	return domain.TaskID(fmt.Sprintf("n%d", w.next)), nil
}

func (w *mentionWorld) PersonOf(_ context.Context, a domain.Account) (domain.Person, bool, error) {
	p, ok := w.people[a.Surface+"/"+a.ID]
	return p, ok, nil
}

func (w *mentionWorld) WaitingDelivery(_ context.Context, _ domain.EventSource, mark string) (string, string, bool, error) {
	for id, ev := range w.events {
		if strings.HasSuffix(ev.Outcome, mark) {
			return id, ev.Outcome, true, nil
		}
	}
	return "", "", false, nil
}

func (w *mentionWorld) TaskSpecs(context.Context) ([]domain.SpecFile, error) { return w.specs, nil }

func (w *mentionWorld) Allowed(context.Context) ([]domain.Repo, error) {
	return []domain.Repo{shop}, nil
}

func (w *mentionWorld) DefaultBranch(context.Context, domain.Repo) (string, error) {
	return "main", nil
}

func (w *mentionWorld) DefaultCommit(context.Context, domain.Repo) (domain.Commit, error) {
	return "c0ffee", nil
}

func (w *mentionWorld) PullHead(_ context.Context, _ domain.Repo, number int) (domain.PullHead, error) {
	if h, ok := w.heads[number]; ok {
		return h, nil
	}
	return domain.PullHead{Ref: fmt.Sprintf("refs/pull/%d/head", number), Commit: "5f0e2b"}, nil
}

func (w *mentionWorld) RecordInbound(_ context.Context, ev domain.InboundEvent) (bool, error) {
	if _, seen := w.events[ev.DeliveryID]; seen {
		return false, nil
	}
	w.events[ev.DeliveryID] = ev
	return true, nil
}

func (w *mentionWorld) ReclaimInbound(_ context.Context, _ domain.EventSource, delivery, outcome string) (bool, error) {
	ev, ok := w.events[delivery]
	if !ok || ev.Outcome != outcome {
		return false, nil
	}
	ev.Outcome = "received"
	w.events[delivery] = ev
	return true, nil
}

func (w *mentionWorld) LinkInbound(context.Context, domain.EventSource, string, domain.TaskID) error {
	return nil
}

func (w *mentionWorld) FinishInbound(_ context.Context, _ domain.EventSource, delivery, outcome string) error {
	ev := w.events[delivery]
	ev.Outcome = outcome
	w.events[delivery] = ev
	return nil
}

func (w *mentionWorld) Inbound(_ context.Context, _ domain.EventSource, delivery string) (domain.InboundEvent, []domain.TaskID, error) {
	return w.events[delivery], nil, nil
}

func (w *mentionWorld) PullOpener(_ context.Context, repo domain.Repo, pull int) (domain.TaskID, bool, error) {
	id, ok := w.pulls[pull]
	return id, ok && repo == shop, nil
}

func (w *mentionWorld) Thread(_ context.Context, k domain.ThreadKey) (domain.Thread, bool, error) {
	th, ok := w.threads[k]
	return th, ok, nil
}

func (w *mentionWorld) OpenThread(_ context.Context, k domain.ThreadKey, th domain.Thread, _ time.Time) (bool, error) {
	if _, ok := w.threads[k]; ok {
		return false, nil
	}
	line := *th.Line
	th.Line = &line
	w.threads[k] = th
	return true, nil
}

func (w *mentionWorld) StartThread(_ context.Context, k domain.ThreadKey, id domain.TaskID) (bool, error) {
	th, ok := w.threads[k]
	if won, raced := w.wins[k]; raced {
		delete(w.wins, k)
		th.Task, w.threads[k] = won, th
		w.won[k] = th
	}
	if !ok || th.Task != "" {
		return false, nil
	}
	th.Task = id
	th.Line.Text = ""
	w.threads[k] = th
	return true, nil
}

func (w *mentionWorld) ClearThreadText(_ context.Context, k domain.ThreadKey) error {
	if th, ok := w.threads[k]; ok {
		th.Line.Text = ""
	}
	return nil
}

func (w *mentionWorld) Asks(context.Context, domain.TaskID) ([]domain.Ask, error) { return nil, nil }

// threadTask is the task the threads row of number on shop holds, empty when there is none or it holds none.
func (w *mentionWorld) threadTask(number int) domain.TaskID {
	c := domain.Comment{Repo: shop, Number: number}
	return w.threads[c.ThreadKey("github")].Task
}

func (w *mentionWorld) HandHeld(_ context.Context, _ domain.TaskID, d domain.MessageData) {
	w.handed = append(w.handed, d)
}

func (w *mentionWorld) ok(_ task.Outcome, err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *mentionWorld) running(id domain.TaskID) {
	w.t.Helper()
	ctx := context.Background()
	w.ok(w.tasks.StartByPerson(ctx, task.StartInput{ID: id, Repo: shop, Prompt: "add the export", By: "ann"}))
	w.ok(w.tasks.Report(ctx, id, task.Report{Kind: task.SlotTaken, Runner: "r1"}))
	w.ok(w.tasks.Report(ctx, id, task.Report{Kind: task.PartsUp, Run: 1, Runner: "r1"}))
}

func mention(delivery string, comment int64, text string) domain.Inbound {
	c := domain.Comment{
		Repo: shop, Number: 90, ID: comment, AuthorID: 4242, Action: domain.CommentCreated, Author: "kai", Surface: "GitHub", Text: text, Ask: text,
		URL: fmt.Sprintf("https://github.com/example-org/shop-web/pull/90#issuecomment-%d", comment), Mentions: true, CanWrite: true,
	}
	return domain.Inbound{Source: "github", DeliveryID: delivery, Event: "issue_comment", Action: "created", Comment: &c}
}

func (w *mentionWorld) receive(in domain.Inbound) domain.InboundResult {
	w.t.Helper()
	res, err := w.svc.Receive(context.Background(), in)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Logf("delivery %s: outcome %q, duplicate %v, tasks %v", in.DeliveryID, res.Outcome, res.Duplicate, res.Tasks)
	return res
}

func (w *mentionWorld) messages(id domain.TaskID) []domain.MessageData {
	var out []domain.MessageData
	for _, r := range w.Events(id) {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, d)
		}
	}
	return out
}

const heardText = "kai on GitHub wrote at https://github.com/example-org/shop-web/pull/90#issuecomment-7; answer with the reply tool:\n\nadd a test for the export"

func TestAMentionReachesTheTaskThatOpenedThePullRequest(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.running("t1")
	w.running("t2")
	w.pulls[90] = "t1"
	res := w.receive(mention("d1", 7, "add a test for the export"))
	if len(res.Tasks) != 1 || res.Tasks[0] != "t1" || res.Outcome != "passed to task t1" {
		t.Errorf("result %+v, want it passed to t1", res)
	}
	got := w.messages("t1")
	if len(got) != 1 || got[0].ID != "github-comment-7" || got[0].By != "" || got[0].Origin == nil || got[0].Origin.Account != "kai" {
		t.Fatalf("t1's message rows %+v, want kai's comment once by its id", got)
	}
	held := domain.HeldLines(w.Events("t1"))
	if len(held) != 1 || held[0].Text != heardText || held[0].Waits != domain.HeldScreen {
		t.Errorf("held %+v, want the line that says who wrote it and where, held for the session", held)
	}
	if len(w.messages("t2")) != 0 {
		t.Errorf("t2, which opened no pull request, heard %+v", w.messages("t2"))
	}
	if len(w.handed) != 1 || w.handed[0].ID != "github-comment-7" {
		t.Errorf("handed %+v, want the line handed to its session once stored", w.handed)
	}
	if ev := w.events["d1"]; ev.Outcome != "passed to task t1" {
		t.Errorf("stored outcome %q", ev.Outcome)
	}
}

func TestARedeliveredMentionIsHeardOnce(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.running("t1")
	w.pulls[90] = "t1"
	w.receive(mention("d1", 7, "add a test for the export"))
	if again := w.receive(mention("d1", 7, "add a test for the export")); !again.Duplicate {
		t.Errorf("the redelivery was not a duplicate: %+v", again)
	}
	if n := len(w.messages("t1")); n != 1 || len(w.handed) != 1 {
		t.Errorf("%d message rows and %d hands after two deliveries, want 1 and 1", n, len(w.handed))
	}
}

func TestAMentionAnOlderReplicaNotedReachesItsTaskOnItsRedelivery(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.running("t1")
	w.pulls[90] = "t1"
	w.events["d1"] = domain.InboundEvent{Source: "github", DeliveryID: "d1", Event: "issue_comment", Action: "created", Outcome: domain.UnroutedMention}
	if res := w.receive(mention("d1", 7, "add a test for the export")); res.Duplicate || res.Outcome != "passed to task t1" {
		t.Errorf("the redelivery of a noted mention: %+v, want it passed to t1", res)
	}
	if again := w.receive(mention("d1", 7, "add a test for the export")); !again.Duplicate {
		t.Errorf("a third delivery was not a duplicate: %+v", again)
	}
	if n := len(w.messages("t1")); n != 1 {
		t.Errorf("%d message rows, want 1", n)
	}
}

func onIssue(in domain.Inbound, number int) domain.Inbound {
	c := *in.Comment
	c.Number, c.OnIssue = number, true
	c.URL = fmt.Sprintf("https://github.com/example-org/shop-web/issues/%d#issuecomment-%d", number, c.ID)
	in.Comment = &c
	return in
}

func (w *mentionWorld) released(id domain.TaskID) {
	w.t.Helper()
	ctx := context.Background()
	w.running(id)
	w.ok(w.tasks.Publish(ctx, id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"}))
	w.clock.Advance(mentionCfg.KeepWindow)
	w.ok(w.tasks.Released(ctx, id))
}

func TestAMentionReopensAnEndedTask(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.released("t1")
	w.pulls[90] = "t1"
	res := w.receive(mention("d1", 7, "add a test for the export"))
	got, err := w.Load(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.Queued || res.Outcome != "passed to task t1, which starts again" {
		t.Fatalf("t1 is %s after the mention, outcome %q; want it queued again", got.State, res.Outcome)
	}
	held := domain.HeldLines(w.Events("t1"))
	if len(held) != 1 || held[0].ID != "github-comment-7" || held[0].Text != heardText || held[0].Waits != domain.HeldStart {
		t.Errorf("held %+v, want the mention held for the start", held)
	}
}

func TestAMentionToATaskThatCannotContinueIsStoredWithWhy(t *testing.T) {
	stopped := newMentionWorld(t, mentionCfg)
	stopped.running("t1")
	stopped.ok(stopped.tasks.Cancel(context.Background(), "t1"))
	stopped.pulls[90] = "t1"
	if res := stopped.receive(mention("d1", 7, "go on")); res.Outcome != "not passed: task t1 was stopped and takes no messages" {
		t.Errorf("a stopped task: outcome %q", res.Outcome)
	}
	if len(stopped.messages("t1")) != 0 {
		t.Errorf("a stopped task kept %+v", stopped.messages("t1"))
	}
	cfg := mentionCfg
	keyless := newMentionWorld(t, cfg)
	keyless.released("t1")
	cfg.OwnKey = func(context.Context, domain.Person, string) error { return &domain.MissingKeyError{} }
	keyless.tasks, keyless.svc = task.New(keyless.Memory, keyless.clock, cfg), inbound.New(inbound.Deps{Store: keyless, Clock: keyless.clock, Config: cfg, Hands: keyless})
	keyless.pulls[90] = "t1"
	res := keyless.receive(mention("d1", 7, "go on"))
	if !strings.HasPrefix(res.Outcome, "not passed: moor could not continue task t1: ") {
		t.Errorf("a task whose starter has no key: outcome %q", res.Outcome)
	}
}
