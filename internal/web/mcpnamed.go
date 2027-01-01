package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// NamedTasks keeps the tasks a chat thread's agent names in its session. A call for a task that is not in a thread gives
// a domain.ErrRefused, with the reason.
type NamedTasks interface {
	NameTask(ctx context.Context, id domain.TaskID, number int, title, ask string) (domain.NamedTask, error)
	FinishNamedTask(ctx context.Context, id domain.TaskID, number int, result, output string) (domain.NamedTask, error)
}

type taskNameArgs struct {
	Number int    `json:"number,omitempty" jsonschema:"the number of a task you named before, to grow its ask or open it again; leave it out for a new task"`
	Title  string `json:"title" jsonschema:"a few words that name the work"`
	Ask    string `json:"ask,omitempty" jsonschema:"what the person asked, in your words"`
}

type taskDoneArgs struct {
	Number int    `json:"number" jsonschema:"the number task_name gave the task"`
	Result string `json:"result" jsonschema:"one line saying what was delivered"`
	Output string `json:"output,omitempty" jsonschema:"where the delivered work is, such as a link"`
}

// addTaskNames is the thread agent's way to name its work and finish it. Neither moves the session: after done the thread
// waits for the next message as it always does.
func (t taskScope) addTaskNames(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "task_name", Description: "Name a piece of work once the person's ask is clear: a title, and in ask what they asked. It returns the task's number and state. " +
		"Name the same number again when the ask grows. Naming moves nothing: your session goes on as it was. Only for a task that runs in a chat thread."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in taskNameArgs) (*mcp.CallToolResult, any, error) {
			n, err := s.deps.NamedTasks.NameTask(ctx, t.task, in.Number, in.Title, in.Ask)
			return namedAnswer(n, err, "task_name", in.Number)
		})
	mcp.AddTool(m, &mcp.Tool{Name: "task_done", Description: "Say a named task is done once its result is delivered, with one line saying what was delivered, and in output where it is. " +
		"The thread stays open: the next message either opens that task again (name its number again) or names a new one."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in taskDoneArgs) (*mcp.CallToolResult, any, error) {
			n, err := s.deps.NamedTasks.FinishNamedTask(ctx, t.task, in.Number, in.Result, in.Output)
			return namedAnswer(n, err, "task_done", in.Number)
		})
}

// namedAnswer is the task's number, title and state in one line, or the refusal in the words the person reads.
func namedAnswer(n domain.NamedTask, err error, tool string, number int) (*mcp.CallToolResult, any, error) {
	switch {
	case errors.Is(err, domain.ErrBadNamedTask):
		return toolRefusal(strings.TrimSuffix(err.Error(), ": "+domain.ErrBadNamedTask.Error()) + "\n"), nil, nil
	case errors.Is(err, domain.ErrNotFound):
		return toolRefusal(fmt.Sprintf("this thread has no task %d; name it first with task_name\n", number)), nil, nil
	}
	if res, err := toolRefusalOf(err, tool); res != nil || err != nil {
		return res, nil, err
	}
	state := "open"
	if n.Done() {
		state = "done"
	}
	return toolText(fmt.Sprintf("task %d, %s: %s\n", n.Number, n.Title, state)), nil, nil
}
