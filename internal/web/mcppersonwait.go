package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type taskWaitArgs struct {
	Task  string `json:"task" jsonschema:"the task's number"`
	After int64  `json:"after,omitempty" jsonschema:"the last row number you have, from task_read or an earlier wait; a task already waiting or done with no later row keeps you waiting"`
}

func (p personScope) addTaskWait(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "task_wait", Description: "Wait until a task ends, its agent's turn ends, or it waits for a person, then answer as task_read does, with each row starting with its time in UTC. " +
		"A wait is cut short after a few minutes: it then says the task still works, and to call again with after set to its last row."},
		func(ctx context.Context, req *mcp.CallToolRequest, in taskWaitArgs) (*mcp.CallToolResult, any, error) {
			return p.taskWait(p.in(ctx), s, req, in)
		})
}

func (p personScope) taskWait(ctx context.Context, s *server, req *mcp.CallToolRequest, in taskWaitArgs) (*mcp.CallToolResult, any, error) {
	if in.After < 0 {
		return toolRefusal("after is a row number, such as 17\n"), nil, nil
	}
	t, res, err := p.seen(ctx, s, in.Task)
	if res != nil || err != nil {
		return res, nil, err
	}
	timed, stopTimer := context.WithTimeout(ctx, cmp.Or(s.cfg.BoxWait, 4*time.Minute))
	defer stopTimer()
	waited, stop := s.untilStopping(timed)
	defer stop()
	var woke bool
	tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), "task "+string(t.ID)+" running", func() {
		woke, err = s.awaitTask(waited, t.ID, in.After)
	})
	if err != nil {
		return nil, nil, err
	}
	if ctx.Err() != nil {
		return nil, nil, fmt.Errorf("the caller left task %s: %w", t.ID, ctx.Err())
	}
	text, last, err := s.taskText(ctx, t.ID, in.After, 0)
	if err != nil {
		return nil, nil, err
	}
	if woke {
		return toolText(text), nil, nil
	}
	return toolText(fmt.Sprintf("task %s is still working: call task_wait again with after=%d\n%s", t.ID, last, text)), nil, nil
}

// awaitTask reads task id as a stream of its page does, until it should wake a wait or ctx ends, and says which.
func (s *server) awaitTask(ctx context.Context, id domain.TaskID, after int64) (bool, error) {
	ctx, wake := context.WithCancel(ctx)
	defer wake()
	woke := false
	err := pumpEvery(ctx, cmp.Or(s.cfg.Poll, pollEvery), func(ctx context.Context) error {
		t, err := s.deps.Tasks.Load(ctx, id)
		if err != nil {
			return fmt.Errorf("load task %s: %w", id, err)
		}
		if woke = wakes(t, after); woke {
			wake()
		}
		return nil
	}, func(context.Context) error { return nil })
	if err != nil && ctx.Err() != nil && !errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	return woke, err
}

// wakes tells whether t is where a wait ends: its agent's turn ended, it ended, it idles, or it waits for a person. A free prompt
// runs on after its turn with IdleUntil set, and a thread's task a message ran runs with it set before its turn began. One that stands so already, with no row since the one the caller has, keeps
// them waiting for what comes next.
func wakes(t domain.Task, after int64) bool {
	fresh := after == 0 || t.LastSeq > after
	switch t.State {
	case domain.Waiting:
		return (t.WaitsForPerson() || t.Idle()) && fresh
	case domain.Done:
		return fresh
	case domain.Running:
		return !t.IdleUntil.IsZero() && !t.InThread && fresh
	case domain.Queued, domain.Starting, domain.Delivering:
		return false
	case domain.Failed, domain.Unanswered, domain.Superseded, domain.Cancelled:
	}
	return true
}
