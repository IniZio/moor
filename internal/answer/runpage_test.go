package answer_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// spy keeps the delivery its poster was last asked to write, so a test reads the sections and not a rendering.
type spy struct {
	*poster
	last domain.Delivery
}

func (s *spy) Body(d domain.Delivery) string {
	s.last = d
	return s.poster.Body(d)
}

// runPageRig is the rig with a service that names the portal's address, and hears of failed tasks.
func runPageRig(t *testing.T) (*rig, *spy) {
	t.Helper()
	r := newRig(t)
	sp := &spy{poster: r.poster}
	r.svc = answer.New(answer.Deps{
		Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": sp},
		Clock: tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)), PublicURL: "https://portal.example.test/",
	})
	r.tasks.NotifyMoved(func(ctx context.Context, tk domain.Task, from domain.State) { _ = r.svc.Failed(ctx, tk, from) })
	return r, sp
}

func lose(t *testing.T, r *rig, id domain.TaskID, text string) {
	t.Helper()
	if _, err := r.tasks.Report(context.Background(), id, task.Report{Kind: task.PartLost, Run: 1, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestATaskThatFailedAfterItsAgentStartedPostsItsReasonAndTheRunLink(t *testing.T) {
	r, sp := runPageRig(t)
	other, id := r.running("review"), r.running("evidence")
	if err := r.publish(other, "d1", "looks fine"); err != nil {
		t.Fatal(err)
	}
	lose(t, r, id, "the box container is gone\n  and\tmore")
	got := sp.last.Sections["evidence"]
	if got.Failure != "the box container is gone and more" || got.RunURL != "https://portal.example.test/tasks/"+string(id) {
		t.Errorf("section %+v", got)
	}
	if r.poster.creates != 1 || r.poster.edits != 1 || sp.last.Sections["review"].Line != "looks fine" {
		t.Errorf("%d creates, %d edits, review section %+v: want one comment edited in place beside the other section", r.poster.creates, r.poster.edits, sp.last.Sections["review"])
	}
}

func TestATaskThatFailedBeforeItsAgentStartedPostsTheReasonOnly(t *testing.T) {
	r, sp := runPageRig(t)
	r.n++
	id := domain.TaskID("early")
	ctx := context.Background()
	_, err := r.tasks.StartByEvent(ctx, task.EventInput{
		ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "lint", File: "tasks/lint.yaml"},
		Event: domain.Event{Source: "forge", Group: "acme/app#7", Rev: "abc"}, Prompt: "p",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartFailed, Run: 1, Text: "no box could be made"}} {
		if _, err := r.tasks.Report(ctx, id, rep); err != nil {
			t.Fatal(err)
		}
	}
	got := sp.last.Sections["lint"]
	if got.Failure != "no box could be made" || got.RunURL != "" {
		t.Errorf("section %+v", got)
	}
}

func TestAFailedTaskThatPublishedKeepsItsAnswerAndAPlainTaskPostsNothing(t *testing.T) {
	r, _ := runPageRig(t)
	id := r.running("evidence")
	if err := r.publish(id, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	failed, err := r.mem.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	failed.State = domain.Failed
	if err := r.svc.Failed(context.Background(), failed, domain.Running); err != nil || r.poster.edits != 0 {
		t.Errorf("a task with a published version: error %v, %d edits", err, r.poster.edits)
	}
	ctx := context.Background()
	if _, err := r.tasks.StartByPerson(ctx, task.StartInput{ID: "p1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "x", By: "Mia"}); err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := r.tasks.Report(ctx, "p1", rep); err != nil {
			t.Fatal(err)
		}
	}
	lose(t, r, "p1", "gone")
	if r.poster.creates != 1 || r.poster.edits != 0 {
		t.Errorf("%d comments made for a plain task", r.poster.creates)
	}
}

func TestARunThatFailsOrIsStoppedKeepsTheLastReportUntilALaterRunReports(t *testing.T) {
	r, sp := runPageRig(t)
	section := func() domain.Section { return sp.last.Sections["evidence"] }
	first := r.running("evidence")
	if err := r.publish(first, "d1", "4 passed"); err != nil {
		t.Fatal(err)
	}
	report := section()
	lose(t, r, r.runningAt("evidence", "bcd"), "connection lost")
	if got := section(); got.Failure != "connection lost" || got.Last == nil || !reflect.DeepEqual(*got.Last, report) {
		t.Fatalf("after one failure the section is %+v, want the failure over %+v", got, report)
	}
	stopped := r.runningAt("evidence", "cde")
	if _, err := r.tasks.Cancel(context.Background(), stopped); err != nil {
		t.Fatal(err)
	}
	if got := section(); got.Task != stopped || got.Failure != "a person stopped it" || got.Last == nil || !reflect.DeepEqual(*got.Last, report) {
		t.Fatalf("after a stop the section is %+v, want the stop over %+v", got, report)
	}
	if err := r.publish(r.runningAt("evidence", "def"), "d2", "5 passed"); err != nil {
		t.Fatal(err)
	}
	if got := section(); got.Line != "5 passed" || got.Failure != "" || got.Last != nil {
		t.Errorf("after a good run the section is %+v, want its report alone", got)
	}
}

func TestAStoppedRunWithNoEarlierReportPostsNothing(t *testing.T) {
	r, _ := runPageRig(t)
	if _, err := r.tasks.Cancel(context.Background(), r.running("evidence")); err != nil {
		t.Fatal(err)
	}
	if r.poster.creates != 0 || r.poster.edits != 0 {
		t.Errorf("%d creates, %d edits", r.poster.creates, r.poster.edits)
	}
}

type asksByTask map[domain.TaskID][]domain.Ask

func (a asksByTask) Asks(_ context.Context, id domain.TaskID) ([]domain.Ask, error) {
	return a[id], nil
}

func TestAnUnansweredTaskPostsThatNobodyAnsweredAndQuotesTheQuestion(t *testing.T) {
	r, sp := runPageRig(t)
	id := r.running("evidence")
	asks := asksByTask{id: {
		{Task: id, Text: "Which port?", Answered: true, Answer: "8080"},
		{Task: id, Text: "Hello or howdy?", Superseded: true},
		{Task: id, Text: "Which greeting: hello or howdy?"},
	}}
	r.svc = answer.New(answer.Deps{
		Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": sp},
		Clock: tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)), Asks: asks, PublicURL: "https://portal.example.test/",
	})
	ended, err := r.mem.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	ended.State, ended.Failure = domain.Unanswered, "nobody answered the ask in time"
	if err := r.svc.Failed(context.Background(), ended, domain.Waiting); err != nil {
		t.Fatal(err)
	}
	got := sp.last.Sections["evidence"]
	if got.Failure != `nobody answered "Which greeting: hello or howdy?"` || got.RunURL != "https://portal.example.test/tasks/"+string(id) || r.poster.creates != 1 {
		t.Errorf("section %+v after %d posts", got, r.poster.creates)
	}
}

func TestAFailedOrUnansweredTaskOfATryPostsNothing(t *testing.T) {
	r, _ := runPageRig(t)
	ctx := context.Background()
	_, err := r.tasks.StartByEvent(ctx, task.EventInput{
		ID: "m1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "lint", File: "tasks/lint.yaml"},
		Event: domain.Event{Source: "forge", Group: domain.EventGroup("acme/app#7").ForTry("m1"), Rev: "abc"}, Prompt: "p",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartFailed, Run: 1, Text: "no box could be made"}} {
		if _, err := r.tasks.Report(ctx, "m1", rep); err != nil {
			t.Fatal(err)
		}
	}
	ended, err := r.mem.Load(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	ended.State = domain.Unanswered
	if err := r.svc.Failed(ctx, ended, domain.Waiting); err != nil || r.poster.creates != 0 {
		t.Errorf("a Try's task: error %v, %d comments", err, r.poster.creates)
	}
}

func TestAFailureReasonWithFoldTagsPostsOnItsOneLineWithTheTagsGone(t *testing.T) {
	for reason, want := range map[string]string{
		"the box failed <details><summary>why</summary>no disk</details>": "the box failed why no disk",
		"the box failed <details>and never closed it":                     "the box failed and never closed it",
		"the box failed </summary><details onclick=x>":                    "the box failed",
	} {
		r, sp := runPageRig(t)
		id := r.running("evidence")
		lose(t, r, id, reason)
		if got := sp.last.Sections["evidence"].Failure; got != want {
			t.Errorf("reason %q posts %q, want %q", reason, got, want)
		}
	}
}
