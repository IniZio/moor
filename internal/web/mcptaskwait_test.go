package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func (f *fakeTaskStarts) WaitForStarted(_ context.Context, caller domain.Task) (domain.StartsWait, error) {
	f.asked = append(f.asked, "wait "+string(caller.ID))
	return f.wait, f.err
}

// startedTasks is a task reader that also lists the tasks the task started.
type startedTasks struct {
	oneTask
	started []domain.Task
}

func (s startedTasks) StartedBy(context.Context, domain.TaskID) ([]domain.Task, error) {
	return s.started, nil
}

func mapRun(id domain.TaskID, state domain.State) domain.Task {
	return domain.Task{ID: id, State: state, Repo: appRepo, Spec: &domain.Spec{Name: "Project map"}}
}

func TestTaskWaitOfTasksThatAllEndedAnswersWithHowTheyEnded(t *testing.T) {
	line := domain.StartsEndedPrefix + " Project map #100 done, no result published."
	f := &fakeTaskStarts{wait: domain.StartsWait{Line: line}}
	text, isErr := callTool(t, taskStartPortal(t, f, forgeTask(), ""), "task_wait", map[string]any{})
	if isErr || text != line+"\n" || len(f.asked) != 1 || f.asked[0] != "wait 7" {
		t.Errorf("error %v, text %q, asked %q", isErr, text, f.asked)
	}
}

func TestTaskWaitOfTasksThatRunNamesThemAndSaysToEndTheTurn(t *testing.T) {
	f := &fakeTaskStarts{wait: domain.StartsWait{Live: []domain.Task{mapRun("100", domain.Running)}}}
	text, isErr := callTool(t, taskStartPortal(t, f, forgeTask(), "https://moor.example"), "task_wait", map[string]any{})
	for _, want := range []string{"Project map #100 https://moor.example/tasks/100", "End your turn", domain.StartsEndedPrefix} {
		if isErr || !strings.Contains(text, want) {
			t.Errorf("error %v, text %q, want it to say %q", isErr, text, want)
		}
	}
}

func TestTaskWaitWhileAPersonIsAskedIsRefused(t *testing.T) {
	asked := forgeTask()
	asked.State = domain.Waiting
	f := &fakeTaskStarts{}
	_, isErr := callTool(t, taskStartPortal(t, f, asked, ""), "task_wait", map[string]any{})
	if !isErr || len(f.asked) != 0 {
		t.Errorf("error %v, asked %q, want a refusal before asking", isErr, f.asked)
	}
}

func TestATaskWaitingForTheTasksItStartedIsRefusedItsTools(t *testing.T) {
	waiting := forgeTask()
	waiting.State, waiting.Awaits = domain.Waiting, domain.AwaitsStarted
	f := &fakeTaskStarts{}
	text, isErr := callTool(t, taskStartPortal(t, f, waiting, ""), "task_start", map[string]any{"name": "Project map"})
	if !isErr || !strings.Contains(text, "waits for the tasks it started") || len(f.asked) != 0 {
		t.Errorf("error %v, text %q, asked %q", isErr, text, f.asked)
	}
}

func TestAPageSaysWhichStartedTasksATaskWaitsFor(t *testing.T) {
	waiting := forgeTask()
	waiting.State, waiting.Awaits = domain.Waiting, domain.AwaitsStarted
	s := &server{deps: Deps{Tasks: startedTasks{started: []domain.Task{mapRun("100", domain.Running), mapRun("101", domain.Done)}}}}
	v := s.waitsFor(context.Background(), waiting)
	if v == nil || v.Waits != "Waiting for Project map #100 to end." || len(v.Tasks) != 1 || v.Tasks[0] != "100" {
		t.Fatalf("wait = %+v, want Project map #100 linked", v)
	}
	if got := waitTag(v); got != "waiting for Project map #100" {
		t.Errorf("tag %q", got)
	}
	asked := forgeTask()
	asked.State = domain.Waiting
	if v := s.startsWait(context.Background(), asked); v != nil {
		t.Errorf("a task waiting for a person shows %+v", v)
	}
}

func TestARowOfATaskWaitingForItsStartedTasksIsNoAsk(t *testing.T) {
	waiting := forgeTask()
	waiting.State, waiting.Awaits = domain.Waiting, domain.AwaitsStarted
	if r := rowOf(domain.TaskListing{Task: waiting}, waiting.CreatedAt, personNames{}); r.Asking || r.needsYou() {
		t.Errorf("row %+v reads as an ask", r)
	}
}
