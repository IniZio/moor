package web

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// addTaskWait is the task's way to carry on in the same run once the tasks it started end. It returns at once: the line
// of how they ended is typed into the agent's terminal later, as an answer to an ask is.
func (t taskScope) addTaskWait(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "task_wait", Description: "Wait for every task this task started with task_start to end, then carry on in this run. " +
		"It returns at once. When this task started none, or all have ended, the answer says how each ended. " +
		"Otherwise end your turn: while this task waits it holds no machine slot and its Boxes sleep with everything in them kept, " +
		"and when the last one ends a line that starts \"" + domain.StartsEndedPrefix + "\" arrives in your terminal, " +
		"giving each task's name, number, how it ended, its result line and its result address. A Box may still be asleep then: box_start wakes it as it was."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			return t.waitStarted(ctx, s)
		})
}

func (t taskScope) waitStarted(ctx context.Context, s *server) (*mcp.CallToolResult, any, error) {
	caller, why, err := s.runningTask(ctx, t.task)
	if why != "" || err != nil {
		return toolRefusal(why), nil, err
	}
	if caller.WaitsForPerson() {
		return toolRefusal("this task waits for a person's answer; wait for the tasks it started once the answer arrives\n"), nil, nil
	}
	if open, err := s.hasOpenAsk(ctx, caller.ID); err != nil || open {
		return toolRefusal("this task has an open ask; wait for the tasks it started once its answer arrives\n"), nil, err
	}
	got, err := s.deps.TaskStarts.WaitForStarted(ctx, caller)
	if res, err := toolRefusalOf(err, "task_wait"); res != nil || err != nil {
		return res, nil, err
	}
	if got.Line != "" {
		return toolText(got.Line + "\n"), nil, nil
	}
	names := make([]string, len(got.Live))
	for i, w := range got.Live {
		names[i] = startedName(w) + " " + s.taskURL(w.ID)
	}
	return toolText(fmt.Sprintf("Waiting for %s. End your turn now. This task holds no machine slot while it waits, and its Boxes sleep with everything in them kept. "+
		"When the last one ends, a line that starts %q arrives in your terminal.\n", strings.Join(names, ", "), domain.StartsEndedPrefix)), nil, nil
}

// hasOpenAsk tells whether the task has an ask that waits for a person. A portal that keeps no asks has none.
func (s *server) hasOpenAsk(ctx context.Context, id domain.TaskID) (bool, error) {
	if s.deps.Asks == nil {
		return false, nil
	}
	list, err := s.deps.Asks.List(ctx, id)
	if err != nil {
		return false, fmt.Errorf("asks of %s: %w", id, err)
	}
	return slices.ContainsFunc(list, domain.Ask.Open), nil
}

// startedName is a task another started as a page names it: its saved task's name and its number.
func startedName(t domain.Task) string {
	name := "task"
	if t.Spec != nil {
		name = string(t.Spec.Name)
	}
	return name + " #" + string(t.ID)
}

// taskURL is the address of task id's page, whole when the portal knows its public address.
func (s *server) taskURL(id domain.TaskID) string {
	at := "/tasks/" + string(id)
	if s.cfg.PublicURL != "" {
		at = strings.TrimRight(s.cfg.PublicURL, "/") + at
	}
	return at
}

// startsWaitRefusal is why a task waiting for the tasks it started is refused a tool: it holds no slot, so it runs nothing.
var startsWaitRefusal = strings.TrimPrefix(domain.ErrWaitsForStarted.Error(), domain.ErrRefused.Error()+": ") + "\n"

// slotGivenUp is why a task that gave up its slot is refused a Box, which it now waits to get back.
var slotGivenUp = strings.TrimPrefix(domain.ErrSlotGivenUp.Error(), domain.ErrRefused.Error()+": ")

// slotWait is the wait of a task a person answered after it gave up its slot.
func slotWait(t domain.Task) *waitView {
	if !t.WantsSlot() || t.WaitsForPerson() {
		return nil
	}
	head, more := "Its question is answered.", "The agent gets the answer when this task's machine has a free slot. It goes ahead of queued tasks."
	if t.Idle() {
		head, more = "A message woke it.", "The agent gets the message when this task's machine has a free slot. It goes ahead of queued tasks."
	}
	v := waitOf(domain.WaitSlotBack, "Waiting for a free slot to carry on.", head, more)
	v.Short = "waiting for a free slot"
	return v
}

// startsWait is the wait of a task for the tasks it started, linking those that still run. One whose started tasks
// cannot be read, or have all ended so it waits for a free slot to carry on, says so without links.
func (s *server) startsWait(ctx context.Context, t domain.Task) *waitView {
	if !t.WaitsForStarted() {
		return nil
	}
	const more = "This task carries on in the same run when they end. It holds no machine slot meanwhile, and its Boxes sleep with everything in them kept."
	started, err := s.deps.Tasks.StartedBy(ctx, t.ID)
	var names, ids []string
	for _, st := range started {
		if st.State.Live() {
			names, ids = append(names, startedName(st)), append(ids, string(st.ID))
		}
	}
	if err != nil || len(ids) == 0 {
		v := waitOf(domain.WaitStartedTasks, "Waiting for a free slot to carry on.", "The tasks it started have ended.", "This task carries on in the same run when its machine has a free slot.")
		v.Short = "waiting for a free slot"
		return v
	}
	who := strings.Join(names, ", ")
	v := waitOf(domain.WaitStartedTasks, "Waiting for "+who+" to end.", "Waiting for the tasks it started:", more)
	v.Tasks, v.Short = ids, "waiting for "+who
	return v.saying("Waiting for " + who + " to end. " + more + " The tasks it waits for:")
}
