package web

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type fakeNamed struct {
	calls []string
	got   domain.NamedTask
	err   error
}

func (f *fakeNamed) NameTask(_ context.Context, id domain.TaskID, number int, title, ask string) (domain.NamedTask, error) {
	f.calls = append(f.calls, fmt.Sprintf("name %s %d %q %q", id, number, title, ask))
	return f.got, f.err
}

func (f *fakeNamed) FinishNamedTask(_ context.Context, id domain.TaskID, number int, result, output string) (domain.NamedTask, error) {
	f.calls = append(f.calls, fmt.Sprintf("done %s %d %q %q", id, number, result, output))
	return f.got, f.err
}

func namedPortal(t *testing.T, f NamedTasks) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		NamedTasks: f, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: holderTerms{}, Tasks: oneTask{t: forgeTask()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

func TestTaskNameAnswersWithTheTasksNumberAndState(t *testing.T) {
	f := &fakeNamed{got: domain.NamedTask{Number: 2, Title: "Fix the footer"}}
	text, isErr := callTool(t, namedPortal(t, f), "task_name", map[string]any{"title": "Fix the footer", "ask": "make it sticky"})
	if isErr || text != "task 2, Fix the footer: open\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
	if !slices.Equal(f.calls, []string{`name 7 0 "Fix the footer" "make it sticky"`}) {
		t.Errorf("called %q, want number 0 for a new task", f.calls)
	}
	callTool(t, namedPortal(t, f), "task_name", map[string]any{"number": 2, "title": "Fix the footer"})
	if last := f.calls[len(f.calls)-1]; last != `name 7 2 "Fix the footer" ""` {
		t.Errorf("called %q, want the number kept", last)
	}
}

func TestTaskDoneAnswersWithTheTasksNumberAndState(t *testing.T) {
	f := &fakeNamed{got: domain.NamedTask{Number: 2, Title: "Fix the footer", DoneAt: time.Unix(1, 0)}}
	text, isErr := callTool(t, namedPortal(t, f), "task_done", map[string]any{"number": 2, "result": "footer is sticky", "output": "https://x/y"})
	if isErr || text != "task 2, Fix the footer: done\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
	if !slices.Equal(f.calls, []string{`done 7 2 "footer is sticky" "https://x/y"`}) {
		t.Errorf("called %q", f.calls)
	}
}

func TestTaskNameAndDoneGiveARefusalAsAnError(t *testing.T) {
	f := &fakeNamed{err: fmt.Errorf("%w: naming a task is for a chat thread's task", domain.ErrRefused)}
	srv := namedPortal(t, f)
	for tool, args := range map[string]map[string]any{"task_name": {"title": "A"}, "task_done": {"number": 1, "result": "ok"}} {
		text, isErr := callTool(t, srv, tool, args)
		if !isErr || text != "naming a task is for a chat thread's task\n" {
			t.Errorf("%s: error %v, text %q, want the reason alone", tool, isErr, text)
		}
	}
	f.err = fmt.Errorf("a done task needs a result line: %w", domain.ErrBadNamedTask)
	if text, isErr := callTool(t, srv, "task_done", map[string]any{"number": 1, "result": " "}); !isErr || text != "a done task needs a result line\n" {
		t.Errorf("error %v, text %q, want the domain's sentence", isErr, text)
	}
	f.err = fmt.Errorf("task 9 of 7: %w", domain.ErrNotFound)
	if text, isErr := callTool(t, srv, "task_done", map[string]any{"number": 9, "result": "ok"}); !isErr || text != "this thread has no task 9; name it first with task_name\n" {
		t.Errorf("error %v, text %q, want the missing number said", isErr, text)
	}
}

func offersNamedTools(t *testing.T, srv *httptest.Server) bool {
	t.Helper()
	cs, err := desk(t, srv, "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	has := func(name string) bool {
		return slices.ContainsFunc(tools.Tools, func(tl *mcp.Tool) bool { return tl.Name == name })
	}
	return has("task_name") && has("task_done")
}

func TestTaskNameIsOnlyOfferedWhereThePortalKeepsNamedTasks(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: holderTerms{}, Tasks: oneTask{t: forgeTask()}})
	if err != nil {
		t.Fatal(err)
	}
	if offersNamedTools(t, timedServer(t, h)) || !offersNamedTools(t, namedPortal(t, &fakeNamed{})) {
		t.Error("the tools must be offered only where the portal keeps named tasks")
	}
}
