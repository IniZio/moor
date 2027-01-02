package store

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

var taskColumns = []string{
	"id", "repo_host", "repo_path", "prompt", "review_prompt", "started_by",
	"spec_name", "spec_file", "event_source", "event_group", "event_rev", "event_context",
	"state", "version", "commit", "ref", "machine_id", "run", "gen", "last_seq",
	"deadline", "keep_until", "failure", "token_owner", "created_at", "ended_at", "draft_of", "harness", "experiments",
	"repos", "idle_until", "prepare", "stuck_until", "awaits", "spec_version", "boxes", "arm_run", "model", "person_waits",
	"in_thread", "session_heard", "self_wake", "self_ask_end", "run_until", "commands", "host", "box_id",
}

var (
	selectTask = "SELECT " + strings.Join(taskColumns, ", ") + " FROM tasks "
	insertTask = "INSERT INTO tasks (" + strings.Join(taskColumns, ", ") + ") VALUES (" + placeholders(len(taskColumns)) + ")"
	// box_id is the last column and only the insert writes it: a save from a task read before its Box was deleted must
	// not point it at the deleted row.
	updateTask = "UPDATE tasks SET " + assignments(taskColumns[1:len(taskColumns)-1]) + " WHERE id = $1"
)

func placeholders(n int) string {
	marks := make([]string, n)
	for i := range marks {
		marks[i] = "$" + strconv.Itoa(i+1)
	}
	return strings.Join(marks, ", ")
}

// assignments numbers the columns from $2, leaving $1 for the id.
func assignments(cols []string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = c + " = $" + strconv.Itoa(i+2)
	}
	return strings.Join(parts, ", ")
}

// taskArgs lists t's values in taskColumns order. Zero times and empty bytes are NULL.
func taskArgs(t domain.Task, version int64) ([]any, error) {
	state, err := t.State.MarshalText()
	if err != nil {
		return nil, fmt.Errorf("task %s: %w", t.ID, err)
	}
	specName, specFile := specArgs(t.Spec)
	source, group, rev, context := eventArgs(t.Event)
	experiments, err := json.Marshal(t.Experiments)
	if err != nil || t.Experiments == nil {
		experiments = []byte("{}")
	}
	repos, err := reposColumn(t)
	if err != nil {
		return nil, fmt.Errorf("task %s repos: %w", t.ID, err)
	}
	prepare, err := prepareArg(t.Prepare)
	if err != nil {
		return nil, fmt.Errorf("task %s prepare: %w", t.ID, err)
	}
	commands := []byte("[]")
	if len(t.Commands) > 0 {
		if commands, err = json.Marshal(t.Commands); err != nil {
			return nil, fmt.Errorf("task %s commands: %w", t.ID, err)
		}
	}
	box, err := boxIDArg(t.InBox)
	if err != nil {
		return nil, fmt.Errorf("task %s: %w", t.ID, err)
	}
	return []any{
		string(t.ID), string(t.Repo.Host), string(t.Repo.Path), t.Prompt, t.ReviewPrompt, t.StartedBy,
		specName, specFile, source, group, rev, context,
		string(state), version, string(t.Commit), t.Ref, string(t.Runner), t.Run, t.Gen, t.LastSeq,
		timeOrNil(t.Deadline), timeOrNil(t.KeepUntil), t.Failure, string(t.TokenOwner), t.CreatedAt, timeOrNil(t.EndedAt), string(t.DraftOf), t.Harness, experiments,
		repos, timeOrNil(t.IdleUntil), prepare, timeOrNil(t.StuckUntil), string(t.Awaits), t.SpecVersion, t.Boxes, string(t.ArmRun), t.Model, t.PersonWaits,
		t.InThread, t.Heard, string(t.SelfWake), timeOrNil(t.SelfAskEnd), timeOrNil(t.RunUntil), commands, string(t.Host), box,
	}, nil
}

func boxIDArg(key domain.TaskID) (any, error) {
	if key == "" {
		return nil, nil
	}
	id, ok := domain.HeldBoxID(key)
	if !ok {
		return nil, fmt.Errorf("%q names no held Box", key)
	}
	return id, nil
}

func prepareArg(p *domain.Prepare) ([]byte, error) {
	if p == nil {
		return nil, nil
	}
	return json.Marshal(p) //nolint:wrapcheck // the caller names the task
}

func specArgs(sp *domain.Spec) (name, file *string) {
	if sp == nil {
		return nil, nil
	}
	n, f := string(sp.Name), sp.File
	return &n, &f
}

func eventArgs(ev *domain.Event) (source, group, rev *string, context []byte) {
	if ev == nil {
		return nil, nil, nil, nil
	}
	s, g, r := string(ev.Source), string(ev.Group), string(ev.Rev)
	return &s, &g, &r, nilIfEmpty(ev.Context)
}

func nilIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

func timeOrNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func scanTask(row pgx.Row) (domain.Task, error) { return scanTaskWith(row) }

// scanTaskWith scans the task columns, then the extra destinations for the columns a query adds after them.
func scanTaskWith(row pgx.Row, extra ...any) (domain.Task, error) {
	var (
		t                            domain.Task
		specName, specFile           *string
		source, group, rev           *string
		context, experiments, repos  []byte
		state                        string
		deadline, keepUntil, endedAt *time.Time
		idleUntil, stuckUntil        *time.Time
		selfAskEnd, runUntil         *time.Time
		commands                     []byte
		box                          *int64
	)
	dest := []any{
		&t.ID, &t.Repo.Host, &t.Repo.Path, &t.Prompt, &t.ReviewPrompt, &t.StartedBy, &specName, &specFile, &source, &group, &rev, &context,
		&state, &t.Version, &t.Commit, &t.Ref, &t.Runner, &t.Run, &t.Gen, &t.LastSeq,
		&deadline, &keepUntil, &t.Failure, &t.TokenOwner, &t.CreatedAt, &endedAt, &t.DraftOf, &t.Harness, &experiments,
		&repos, &idleUntil, &t.Prepare, &stuckUntil, &t.Awaits, &t.SpecVersion, &t.Boxes, &t.ArmRun, &t.Model, &t.PersonWaits,
		&t.InThread, &t.Heard, &t.SelfWake, &selfAskEnd, &runUntil, &commands, &t.Host, &box,
	}
	err := row.Scan(append(dest, extra...)...)
	if err != nil {
		return domain.Task{}, fmt.Errorf("scan task: %w", err)
	}
	if t.State, err = domain.ParseState(state); err != nil {
		return domain.Task{}, fmt.Errorf("task %s: %w", t.ID, err)
	}
	if specName != nil {
		t.Spec = &domain.Spec{Name: domain.SpecName(*specName), File: *specFile}
	}
	if source != nil {
		t.Event = &domain.Event{Source: domain.EventSource(*source), Group: domain.EventGroup(*group), Rev: domain.Revision(*rev), Context: context}
	}
	if err := json.Unmarshal(experiments, &t.Experiments); err != nil || len(t.Experiments) == 0 {
		t.Experiments = nil
	}
	if t.Repos, t.OwnsNoRepo, err = reposOfColumn(repos); err != nil {
		return domain.Task{}, fmt.Errorf("task %s repos: %w", t.ID, err)
	}
	t.CreatedAt = t.CreatedAt.UTC()
	t.Deadline, t.KeepUntil, t.EndedAt, t.IdleUntil, t.StuckUntil = utc(deadline), utc(keepUntil), utc(endedAt), utc(idleUntil), utc(stuckUntil)
	t.SelfAskEnd, t.RunUntil = utc(selfAskEnd), utc(runUntil)
	if err := json.Unmarshal(commands, &t.Commands); err != nil {
		return domain.Task{}, fmt.Errorf("task %s commands: %w", t.ID, err)
	}
	if len(t.Commands) == 0 {
		t.Commands = nil
	}
	if box != nil {
		t.InBox = domain.HeldBoxKey(*box)
	}
	return t, nil
}

func utc(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}
