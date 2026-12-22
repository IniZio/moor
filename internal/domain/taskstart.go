package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// TaskSource is the source of the event of a task that another task started. Its Context is a TaskStartContext.
const TaskSource EventSource = "task"

// MaxTaskStarts is how many tasks task_start hands one task in its run, started by it or running already.
const MaxTaskStarts = 3

// TaskStartContext is the context of the event of a task another task started: who started it, which saved task, the
// text that followed its prompt, and the inputs it gave by name. It is where the parent id lives, since a started task
// is an ordinary event task.
type TaskStartContext struct {
	Parent TaskID            `json:"parent"`
	Saved  SpecName          `json:"saved"`
	Input  string            `json:"input,omitempty"`
	Inputs map[string]string `json:"inputs,omitempty"`
}

// Group is the event group of the start: TaskStartGroup of its text, and of its inputs too when it gave any, so a start
// with other inputs is another group.
func (c TaskStartContext) Group() EventGroup {
	key := strings.TrimSpace(c.Input)
	if len(c.Inputs) > 0 {
		raw, _ := json.Marshal(c.Inputs) //nolint:errchkjson // a map of text always encodes
		key += "\x00" + string(raw)
	}
	return TaskStartGroup(key)
}

// StartedByTask tells whether another task started the task, and which.
func (t Task) StartedByTask() (TaskID, bool) {
	if t.Event == nil || t.Event.Source != TaskSource {
		return "", false
	}
	var c TaskStartContext
	if json.Unmarshal(t.Event.Context, &c) != nil || c.Parent == "" {
		return "", true
	}
	return c.Parent, true
}

// MadeBefore tells whether t was made before o: by creation time, then the length of the id and the id, the order the
// store lists the tasks of one work in.
func (t Task) MadeBefore(o Task) bool {
	if !t.CreatedAt.Equal(o.CreatedAt) {
		return t.CreatedAt.Before(o.CreatedAt)
	}
	if len(t.ID) != len(o.ID) {
		return len(t.ID) < len(o.ID)
	}
	return t.ID < o.ID
}

// TaskStartGroup is the event group of a start of a saved task with input: the same input is the same group, so a
// start while one runs finds it.
func TaskStartGroup(input string) EventGroup {
	sum := sha256.Sum256([]byte(strings.TrimSpace(input)))
	return EventGroup("input-" + hex.EncodeToString(sum[:])[:16])
}

// StartsWait is the answer to a task's wait for the tasks it started: Line, how they came out, when they had all ended so
// the task goes on at once, or else Live, those it now waits for.
type StartsWait struct {
	Line string
	Live []Task
}

// StartedTask is the answer to a task's start of a saved task: the task, whether it was running already so the
// start made none, and the run it waits behind.
type StartedTask struct {
	Task    Task
	Running bool
	// Behind is the older run of the same saved task on the same repository that holds Task in the queue, nil when none does.
	Behind *Task
}
