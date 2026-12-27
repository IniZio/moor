package main

import (
	"context"
	"testing"
	"time"

	"github.com/oauth2-proxy/mockoidc"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// fixedReader reads every kept delivery as the one said line in.
type fixedReader struct{ said domain.Said }

func (f fixedReader) Read(_ context.Context, ev domain.InboundEvent) (domain.Inbound, error) {
	return domain.Inbound{Source: slack.Source, DeliveryID: ev.DeliveryID, Said: &f.said}, nil
}

// wiredThread is an assembled portal, with a thread of Kai's whose running task waits on one question.
type wiredThread struct {
	p      *portal
	db     *store.Store
	task   domain.TaskID
	ask    domain.Ask
	thread string
}

func newWiredThread(t *testing.T) wiredThread {
	t.Helper()
	ctx := context.Background()
	m, err := mockoidc.Run()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown() })
	dsn := pgtest.SchemaDSN(t)
	cfg := testConfig(t, dsn)
	cfg.publicURL = "https://portal.example.test"
	cfg.signIn = signInConfig{mode: signInOIDC, oidc: oidcConfigOf(m)}
	if err := cfg.signIn.check(); err != nil {
		t.Fatal(err)
	}
	p, err := assemble(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	w := wiredThread{p: p, db: db, thread: "T0TEST/C0SHOP/1766000000.000100"}
	w.task = w.startTask(t)
	w.ask = w.waitOnQuestion(t)
	return w
}

// startTask starts Kai's task on the thread and has it running.
func (w *wiredThread) startTask(t *testing.T) domain.TaskID {
	t.Helper()
	ctx := context.Background()
	tasks := task.New(w.db, systemClock{}, task.Config{})
	id, err := w.db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.StartByPerson(ctx, task.StartInput{ID: id, Repo: shopWeb, Prompt: "Fix the checkout", By: kaiPerson}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := tasks.Report(ctx, id, r); err != nil {
			t.Fatal(err)
		}
	}
	key := domain.ThreadKey{Surface: string(slack.Source), Ref: w.thread}
	line := &domain.MessageData{Role: domain.RolePerson, Text: "fix the checkout"}
	if opened, err := w.db.OpenThread(ctx, key, domain.Thread{StartedBy: kaiPerson, Line: line}, time.Now()); err != nil || !opened {
		t.Fatalf("open thread: %v %v", opened, err)
	}
	if took, err := w.db.StartThread(ctx, key, id); err != nil || !took {
		t.Fatalf("start thread: %v %v", took, err)
	}
	return id
}

// waitOnQuestion has the task's agent ask its one question, as the ask tool does.
func (w *wiredThread) waitOnQuestion(t *testing.T) domain.Ask {
	t.Helper()
	ctx := context.Background()
	ask, err := w.db.AddAsk(ctx, domain.Ask{Task: w.task, Key: "q-1", Kind: domain.AskQuestion, Text: "Which environment?", Delivery: domain.AnswerDue})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := task.New(w.db, systemClock{}, task.Config{}).Asked(ctx, w.task); err != nil {
		t.Fatal(err)
	}
	return ask
}

// The portal as assemble wires it, not the test rig's: a line in the thread of a task that waits on its one question
// answers it through the same asks, store and runners the run page's answer route has.
func TestTheAssembledPortalLetsALineInAThreadAnswerItsTasksQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	w := newWiredThread(t)
	if err := w.p.events.Keep(ctx, domain.InboundEvent{Source: slack.Source, DeliveryID: "wired-1", Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	said := domain.Said{Thread: w.thread, Ref: w.thread, By: meiPerson, Who: slackMei, Name: "Mei", Text: "use staging"}
	w.p.events.ReadKept(ctx, slack.Source, fixedReader{said})
	list, err := w.db.Asks(ctx, w.task)
	if err != nil || len(list) != 1 || !list[0].Answered || list[0].Answer != "use staging" || list[0].By != meiPerson || list[0].ID != w.ask.ID {
		t.Fatalf("asks %+v (%v), want the question answered \"use staging\" by Mei", list, err)
	}
	if got, err := w.db.Load(ctx, w.task); err != nil || got.State != domain.Running {
		t.Errorf("the task is %+v (%v), want running", got.State, err)
	}
	ev, _, err := w.db.Inbound(ctx, slack.Source, "wired-1")
	if err != nil || ev.Outcome != "answered ask 1 of task "+string(w.task) {
		t.Errorf("outcome %q (%v)", ev.Outcome, err)
	}
}
