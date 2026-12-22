package web

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type fakeTaskStarts struct {
	asked []string
	reply domain.StartedTask
	wait  domain.StartsWait
	err   error
}

func (f *fakeTaskStarts) StartForTask(_ context.Context, caller domain.Task, name, input string, _ map[string]string) (domain.StartedTask, error) {
	f.asked = append(f.asked, fmt.Sprintf("%s %s %q", caller.ID, name, input))
	return f.reply, f.err
}

func taskStartPortal(t *testing.T, f TaskStarts, task domain.Task, public string) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", PublicURL: public}, Deps{
		TaskStarts: f, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: holderTerms{}, Tasks: oneTask{t: task},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

func startedTask() domain.Task {
	return domain.Task{ID: "100", State: domain.Queued, Repo: appRepo}
}

func TestTaskStartAnswersWithTheStartedTasksNumberAndAddress(t *testing.T) {
	f := &fakeTaskStarts{reply: domain.StartedTask{Task: startedTask()}}
	srv := taskStartPortal(t, f, forgeTask(), "https://moor.example")
	text, isErr := callTool(t, srv, "task_start", map[string]any{"name": "Project map", "input": "the cart has no map"})
	if isErr || text != "started task 100 on oursky/app: https://moor.example/tasks/100\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
	if !slices.Equal(f.asked, []string{`7 Project map "the cart has no map"`}) {
		t.Errorf("asked %q, want the calling task, the name and the input", f.asked)
	}
}

func TestTaskStartOfARunningTaskSaysNothingStarted(t *testing.T) {
	running := startedTask()
	running.State = domain.Running
	f := &fakeTaskStarts{reply: domain.StartedTask{Task: running, Running: true}}
	text, isErr := callTool(t, taskStartPortal(t, f, forgeTask(), ""), "task_start", map[string]any{"name": "Project map"})
	if isErr || text != "task 100 is running already for that input on oursky/app: /tasks/100\nnothing started\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
}

func TestTaskStartRefusedGivesTheReasonAsAnError(t *testing.T) {
	f := &fakeTaskStarts{err: fmt.Errorf("%w: this run has started 3 tasks already, the most a run starts", domain.ErrRefused)}
	text, isErr := callTool(t, taskStartPortal(t, f, forgeTask(), ""), "task_start", map[string]any{"name": "Project map"})
	if !isErr || text != "this run has started 3 tasks already, the most a run starts\n" {
		t.Errorf("error %v, text %q, want the reason alone", isErr, text)
	}
}

func TestTaskStartOfATaskThatHasEndedIsRefusedBeforeAsking(t *testing.T) {
	ended := forgeTask()
	ended.State = domain.Done
	f := &fakeTaskStarts{}
	_, isErr := callTool(t, taskStartPortal(t, f, ended, ""), "task_start", map[string]any{"name": "Project map"})
	if !isErr || len(f.asked) != 0 {
		t.Errorf("error %v, asked %q, want a refusal and no start", isErr, f.asked)
	}
}

func TestTaskStartIsOnlyOfferedWhereThePortalCanStartTasks(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: holderTerms{}, Tasks: oneTask{t: forgeTask()}})
	if err != nil {
		t.Fatal(err)
	}
	for srv, want := range map[*httptest.Server]bool{timedServer(t, h): false, taskStartPortal(t, &fakeTaskStarts{}, forgeTask(), ""): true} {
		cs, err := desk(t, srv, "task.seven", nil)
		if err != nil {
			t.Fatal(err)
		}
		tools, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if has := slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "task_start" }); has != want {
			t.Errorf("task_start offered = %v, want %v", has, want)
		}
	}
}
