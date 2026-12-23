package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// TaskStarts starts a saved task for a task whose saved task lists it in permissions.tasks. It gives a
// domain.ErrRefused, with the reason, for a start that is refused.
type TaskStarts interface {
	StartForTask(ctx context.Context, caller domain.Task, name, input string, inputs map[string]string) (domain.StartedTask, error)
	// WaitForStarted has caller wait for the tasks it started, or says how they came out when none still runs.
	WaitForStarted(ctx context.Context, caller domain.Task) (domain.StartsWait, error)
}

type startSavedArgs struct {
	Name   string            `json:"name" jsonschema:"the saved task to start, a name this task's saved task lists in permissions.tasks"`
	Input  string            `json:"input,omitempty" jsonschema:"text that follows the saved task's prompt, such as the need it should work on"`
	Inputs map[string]string `json:"inputs,omitempty" jsonschema:"the saved task's on.workflow_dispatch.inputs by name, each value as text, such as {\"env\": \"staging\"}"`
}

// addTaskStart is the task's way to start the saved tasks its own saved task lists. The started task runs on this
// task's repository under that saved task's own grants.
func (t taskScope) addTaskStart(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "task_start", Description: "Start a saved task that this task's saved task lists in permissions.tasks, " +
		"on this task's repository and with that saved task's own grants. Give input to follow its prompt, and inputs by the names its on.workflow_dispatch.inputs declare. " +
		"It returns the started task's number and address. A refused start names the inputs the saved task declares. " +
		"A task started this way, or measured by a Try, starts nothing, a run starts at most 3 tasks, and the same name, input and inputs while one runs returns that task. " +
		"It waits while another run of that saved task is working on the repository, and the answer says which."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in startSavedArgs) (*mcp.CallToolResult, any, error) {
			return t.startSaved(ctx, s, in)
		})
}

func (t taskScope) startSaved(ctx context.Context, s *server, in startSavedArgs) (*mcp.CallToolResult, any, error) {
	caller, why, err := s.runningTask(ctx, t.task)
	if why != "" || err != nil {
		return toolRefusal(why), nil, err
	}
	got, err := s.deps.TaskStarts.StartForTask(ctx, caller, strings.TrimSpace(in.Name), in.Input, in.Inputs)
	if res, err := toolRefusalOf(err, "task_start"); res != nil || err != nil {
		return res, nil, err
	}
	at := "/tasks/" + string(got.Task.ID)
	if s.cfg.PublicURL != "" {
		at = strings.TrimRight(s.cfg.PublicURL, "/") + at
	}
	if got.Running {
		return toolText(fmt.Sprintf("task %s is running already for that input on %s: %s\n%snothing started\n", got.Task.ID, got.Task.Repo.Path, at, queuedBehind(got))), nil, nil
	}
	return toolText(fmt.Sprintf("started task %s on %s: %s\n%s", got.Task.ID, got.Task.Repo.Path, at, queuedBehind(got))), nil, nil
}

// queuedBehind is the line that says the started task waits for the run ahead of it, and is empty when it waits for none.
func queuedBehind(got domain.StartedTask) string {
	if got.Behind == nil {
		return ""
	}
	return fmt.Sprintf("queued behind %s #%s, which is working on this repository; task %s starts when it ends\n", got.Behind.Spec.Name, got.Behind.ID, got.Task.ID)
}
