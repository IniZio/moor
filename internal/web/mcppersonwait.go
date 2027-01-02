package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type taskWaitArgs struct {
	Task  string `json:"task" jsonschema:"the task's number"`
	After int64  `json:"after,omitempty" jsonschema:"the last row number you have, from task_read or an earlier wait; a task with no turn end, question or end since that row keeps you waiting"`
}

func (p personScope) addTaskWait(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "task_wait", Description: "Wait until a task ends, its agent's turn ends, or it waits for a person, then answer as task_read does, with each row starting with its time in UTC. " +
		"Without after, a task that already stands so answers at once. " +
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
		if woke, err = s.wakes(ctx, t, after); err != nil {
			return err
		}
		if woke {
			wake()
		}
		return nil
	}, func(context.Context) error { return nil })
	if err != nil && ctx.Err() != nil && !errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	return woke, err
}

// wakes tells whether a wait from row after ends on t: no message can carry t on, or t is at rest and came to it since.
func (s *server) wakes(ctx context.Context, t domain.Task, after int64) (bool, error) {
	switch {
	case !t.State.Live() && t.State != domain.Done:
		return true, nil
	case !atRest(t) || after != 0 && t.LastSeq <= after:
		return false, nil
	case after == 0:
		return true, nil
	}
	rows, err := s.eventsAfter(ctx, t.ID, after)
	return slices.ContainsFunc(rows, func(r domain.EventRow) bool { return r.Seq <= t.LastSeq && broughtToRest(r) }), err
}

// atRest tells whether t stands where a wait ends: its agent's turn ended, it is done, or it waits for a person. A free prompt
// runs on after its turn with IdleUntil set, and a thread's task a message ran runs with it set before its turn began.
func atRest(t domain.Task) bool {
	return t.State == domain.Done || t.WaitsForPerson() || t.Idle() || t.State == domain.Running && !t.IdleUntil.IsZero() && !t.InThread
}

// broughtToRest tells the rows that bring a task to rest, or to rest anew: it moved, its agent's turn ended, or its agent
// asked. Any other row, such as the note of a slot given up, leaves a task at rest as it was.
func broughtToRest(r domain.EventRow) bool {
	var d struct {
		Text  string          `json:"text"`
		Event domain.AskEvent `json:"event"`
	}
	if json.Unmarshal(r.Data, &d) != nil {
		return false
	}
	phase, _ := domain.NotePhase(d.Text)
	return r.Kind == domain.KindState || r.Kind == domain.KindNote && phase == domain.PhaseTurn || r.Kind == domain.KindAsk && d.Event == domain.AskCreated
}
