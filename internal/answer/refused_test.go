package answer_test

import (
	"context"
	"strings"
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

type blockedByTask map[domain.TaskID][]domain.BlockedRequest

func (b blockedByTask) BlockedRequests(_ context.Context, id domain.TaskID) ([]domain.BlockedRequest, error) {
	return b[id], nil
}

// refusedRig is the rig with a service that reads blocked, names the portal's address, and hears of failed tasks.
func refusedRig(t *testing.T, blocked blockedByTask) (*rig, *spy) {
	t.Helper()
	r := newRig(t)
	sp := &spy{poster: r.poster}
	r.svc = answer.New(answer.Deps{
		Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": sp},
		Clock: tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)), Blocked: blocked, PublicURL: "https://portal.example.test/",
	})
	r.tasks.NotifyFailed(func(ctx context.Context, tk domain.Task, from domain.State) { _ = r.svc.Failed(ctx, tk, from) })
	return r, sp
}

func hosts(names ...string) []domain.BlockedRequest {
	var out []domain.BlockedRequest
	at := time.Date(2026, 11, 28, 9, 1, 0, 0, time.UTC)
	for i, n := range names {
		out = append(out, domain.BlockedRequest{ID: domain.BlockedID(i + 1), Host: n + ".example.com", Port: 443, Method: "GET", Count: 2, FirstAt: at.Add(time.Duration(i) * time.Minute)})
	}
	return out
}

func lose(t *testing.T, r *rig, id domain.TaskID, text string) {
	t.Helper()
	if _, err := r.tasks.Report(context.Background(), id, task.Report{Kind: task.PartLost, Run: 1, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestADoneAnswerNamesTheFirstThreeRefusedHostsAndCountsTheRest(t *testing.T) {
	blocked := blockedByTask{}
	r, sp := refusedRig(t, blocked)
	id := r.running("evidence")
	blocked[id] = hosts("a", "b", "c", "d", "e")
	if err := r.publish(id, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	got := sp.last.Sections["evidence"]
	if strings.Join(got.Refused, ",") != "a.example.com,b.example.com,c.example.com" || got.RefusedMore != 2 || got.RunURL != "https://portal.example.test/tasks/"+string(id) || got.Failure != "" {
		t.Errorf("section %+v", got)
	}
}

func TestAnAnswerWithNothingRefusedHasNoRefusedLine(t *testing.T) {
	r, sp := refusedRig(t, blockedByTask{})
	id := r.running("evidence")
	if err := r.publish(id, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	if got := sp.last.Sections["evidence"]; len(got.Refused) != 0 || got.RefusedMore != 0 {
		t.Errorf("section %+v", got)
	}
}

func TestATaskThatFailedAfterItsAgentStartedPostsItsReasonTheRefusedHostsAndTheRunLink(t *testing.T) {
	blocked := blockedByTask{}
	r, sp := refusedRig(t, blocked)
	other, id := r.running("review"), r.running("evidence")
	blocked[id] = hosts("a", "b")
	if err := r.publish(other, "d1", "looks fine"); err != nil {
		t.Fatal(err)
	}
	lose(t, r, id, "the box container is gone\n  and\tmore")
	got := sp.last.Sections["evidence"]
	if got.Failure != "the box container is gone and more" || strings.Join(got.Refused, ",") != "a.example.com,b.example.com" || got.RunURL != "https://portal.example.test/tasks/"+string(id) {
		t.Errorf("section %+v", got)
	}
	if r.poster.creates != 1 || r.poster.edits != 1 || sp.last.Sections["review"].Line != "looks fine" {
		t.Errorf("%d creates, %d edits, review section %+v: want one comment edited in place beside the other section", r.poster.creates, r.poster.edits, sp.last.Sections["review"])
	}
}

func TestATaskThatFailedBeforeItsAgentStartedPostsTheReasonOnly(t *testing.T) {
	blocked := blockedByTask{}
	r, sp := refusedRig(t, blocked)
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
	blocked[id] = hosts("a")
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartFailed, Run: 1, Text: "no box could be made"}} {
		if _, err := r.tasks.Report(ctx, id, rep); err != nil {
			t.Fatal(err)
		}
	}
	got := sp.last.Sections["lint"]
	if got.Failure != "no box could be made" || len(got.Refused) != 0 || got.RunURL != "" {
		t.Errorf("section %+v", got)
	}
}

func TestAFailedTaskThatPublishedKeepsItsAnswerAndAPlainTaskPostsNothing(t *testing.T) {
	r, _ := refusedRig(t, nil)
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

type asksByTask map[domain.TaskID][]domain.Ask

func (a asksByTask) Asks(_ context.Context, id domain.TaskID) ([]domain.Ask, error) {
	return a[id], nil
}

func TestAnUnansweredTaskPostsThatNobodyAnsweredAndQuotesTheQuestion(t *testing.T) {
	r, sp := refusedRig(t, blockedByTask{})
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
	r, _ := refusedRig(t, blockedByTask{})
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
		r, sp := refusedRig(t, blockedByTask{})
		id := r.running("evidence")
		lose(t, r, id, reason)
		if got := sp.last.Sections["evidence"].Failure; got != want {
			t.Errorf("reason %q posts %q, want %q", reason, got, want)
		}
	}
}
