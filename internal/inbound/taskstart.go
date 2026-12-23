package inbound

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// StartForTask starts the saved task name on the repository of caller, a task whose saved task lists name in
// permissions.tasks, with input after the saved task's prompt and inputs, by name, checked against its declared inputs. The started task is an event task of the task source and
// runs under its own saved task's grants. A task that a task started starts nothing, and a task starts at most
// domain.MaxTaskStarts. A task that a Try measures starts the saved tasks its own text lists, and the task it starts is of its
// arm: it holds the caller's arm run, home commit and pins, and it joins only the tasks of that arm. A start of the same saved task, input and inputs while one runs returns that task and starts none. The
// answer names the older run of that saved task that holds the started task in the queue. A refusal is a
// domain.ErrRefused and is noted on caller.
func (s *Service) StartForTask(ctx context.Context, caller domain.Task, name, input string, inputs map[string]string) (domain.StartedTask, error) {
	if s.d.Callers == nil {
		return domain.StartedTask{}, fmt.Errorf("%w: this portal lets no task start a task", domain.ErrRefused)
	}
	got, err := s.startFor(ctx, caller, name, domain.TaskStartContext{Parent: caller.ID, Saved: domain.SpecName(name), Input: strings.TrimSpace(input), Inputs: inputs})
	if errors.Is(err, domain.ErrRefused) {
		if noteErr := s.d.Callers.Note(ctx, caller.ID, domain.NoteText(domain.PhaseTaskRefused, domain.RefusedStartDetail(name, strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ")))); noteErr != nil {
			s.d.Log.Warn("note a refused task start", "task", caller.ID, "err", noteErr)
		}
	}
	return got, err
}

func refusal(format string, args ...any) error {
	return fmt.Errorf("%w: %s", domain.ErrRefused, fmt.Sprintf(format, args...))
}

func (s *Service) startFor(ctx context.Context, caller domain.Task, name string, start domain.TaskStartContext) (domain.StartedTask, error) {
	if _, byTask := caller.StartedByTask(); byTask {
		return domain.StartedTask{}, refusal("this task was started by a task, and a task started this way starts nothing")
	}
	file, err := s.listedFor(ctx, caller, name)
	if err != nil {
		return domain.StartedTask{}, err
	}
	group := start.Group()
	// The group of a task of an arm ends with the arm's id, as the task service makes it, so a start looks for a live task there.
	armGroup := group
	if caller.Measured() {
		armGroup = group.ForTry(caller.ArmRun)
	}
	live, err := s.d.Callers.LiveInGroup(ctx, caller.Repo, file.Spec.Name, domain.TaskSource, armGroup)
	if err != nil {
		return domain.StartedTask{}, fmt.Errorf("live tasks of %s: %w", file.Spec.Name, err)
	}
	if len(live) > 0 {
		s.handOver(ctx, caller, live[0], file.Spec.Name)
		behind, err := s.behind(ctx, live[0])
		return domain.StartedTask{Task: live[0], Running: true, Behind: behind}, err
	}
	started, err := s.d.Callers.StartedBy(ctx, caller.ID)
	if err != nil {
		return domain.StartedTask{}, fmt.Errorf("tasks started by %s: %w", caller.ID, err)
	}
	if len(started) >= domain.MaxTaskStarts {
		return domain.StartedTask{}, refusal("this run has started %d tasks already, the most a run starts", len(started))
	}
	out, err := s.startSaved(ctx, caller, file, start, group)
	if err != nil {
		return domain.StartedTask{}, err
	}
	s.noteStarted(ctx, caller, out.Task.ID, file.Spec.Name)
	behind, err := s.behind(ctx, out.Task)
	return domain.StartedTask{Task: out.Task, Behind: behind}, err
}

// handOver notes on caller the running task t a start answered with, once, as a task it started: its wait and its page
// then cover t as they cover a task it started itself.
func (s *Service) handOver(ctx context.Context, caller, t domain.Task, name domain.SpecName) {
	handed, err := s.d.Callers.StartedBy(ctx, caller.ID)
	if err != nil {
		s.d.Log.Warn("tasks started by the caller not read", "task", caller.ID, "err", err)
	}
	if err == nil && !slices.ContainsFunc(handed, func(h domain.Task) bool { return h.ID == t.ID }) {
		s.noteStarted(ctx, caller, t.ID, name)
	}
}

// noteStarted notes on caller that a start handed it task id of the saved task name: the data its wait, its wake and its
// page read the tasks it started from.
func (s *Service) noteStarted(ctx context.Context, caller domain.Task, id domain.TaskID, name domain.SpecName) {
	if err := s.d.Callers.Note(ctx, caller.ID, domain.NoteText(domain.PhaseTaskStarted, fmt.Sprintf("#%s %s", id, name))); err != nil {
		s.d.Log.Warn("note a task start", "task", caller.ID, "err", err)
	}
}

// behind is the run that holds the queued task t, nil for a task that nothing holds.
func (s *Service) behind(ctx context.Context, t domain.Task) (*domain.Task, error) {
	if t.State != domain.Queued || s.d.Ahead == nil {
		return nil, nil
	}
	ahead, found, err := s.d.Ahead.RunAhead(ctx, t)
	if err != nil || !found {
		return nil, err //nolint:wrapcheck // the store's own error
	}
	return &ahead, nil
}

// listedFor is the saved task name, once the saved task caller runs from lists it.
func (s *Service) listedFor(ctx context.Context, caller domain.Task, name string) (domain.SpecFile, error) {
	files, err := s.d.Specs.TaskSpecs(ctx)
	if err != nil {
		return domain.SpecFile{}, fmt.Errorf("task specs: %w", err)
	}
	if caller.Spec == nil {
		return domain.SpecFile{}, refusal("this task did not start from a saved task, so it has no saved task that lists a task to start")
	}
	listed, err := s.listedBy(ctx, caller, files)
	if err != nil {
		return domain.SpecFile{}, err
	}
	if !slices.Contains(listed, domain.SpecName(name)) {
		if len(listed) == 0 {
			return domain.SpecFile{}, refusal("the saved task %q lists no task this task may start", caller.Spec.Name)
		}
		return domain.SpecFile{}, refusal("the saved task %q does not list %q. It lists: %s", caller.Spec.Name, name, joinNames(listed))
	}
	i := slices.IndexFunc(files, func(f domain.SpecFile) bool { return f.Valid() && string(f.Spec.Name) == name })
	if i < 0 {
		return domain.SpecFile{}, refusal("no saved task is named %q any more", name)
	}
	return files[i], nil
}

// listedBy is the tasks the saved task text caller runs lists: the live text for a task no Try measures, and the text a
// measured task runs, its Try's draft or its saved version, for one a Try measures.
func (s *Service) listedBy(ctx context.Context, caller domain.Task, files []domain.SpecFile) ([]domain.SpecName, error) {
	if caller.Measured() && s.d.RunText != nil {
		text, err := s.d.RunText(ctx, caller)
		if err != nil {
			return nil, fmt.Errorf("the saved task text of task %s: %w", caller.ID, err)
		}
		return text.Tasks, nil
	}
	own := slices.IndexFunc(files, func(f domain.SpecFile) bool { return f.Valid() && f.File == caller.Spec.File })
	if own < 0 {
		return nil, refusal("no saved task %q is left to say which tasks this task may start", caller.Spec.Name)
	}
	return files[own].Spec.Tasks, nil
}

func joinNames(names []domain.SpecName) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strconv.Quote(string(n))
	}
	return strings.Join(out, ", ")
}

func (s *Service) startSaved(ctx context.Context, caller domain.Task, file domain.SpecFile, start domain.TaskStartContext, group domain.EventGroup) (task.Outcome, error) {
	var denied *domain.NotAllowedError
	if err := s.allowed(ctx, file.Spec, caller.Repo); errors.As(err, &denied) {
		return task.Outcome{}, refusal("%s", denied.Error())
	} else if err != nil {
		return task.Outcome{}, err
	}
	occ, err := s.repoEvent(ctx, file, caller.Repo, "", "")
	if err != nil {
		return task.Outcome{}, err
	}
	prompts, err := startPrompts(file.Spec, occ, start)
	if err != nil {
		return task.Outcome{}, err
	}
	id, err := s.d.Numbers.NextTaskID(ctx)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("task number: %w", err)
	}
	from, err := json.Marshal(start)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("encode the event of %s: %w", id, err)
	}
	occ.Event = domain.Event{Source: domain.TaskSource, Group: group, Rev: domain.Revision("task-" + string(id)), Context: from}
	in := eventInput(id, &occ, file, prompts, "")
	in.CancelInProgress = false
	if caller.Measured() {
		if err := armOf(caller, file, &in); err != nil {
			return task.Outcome{}, err
		}
	}
	out, err := s.d.Tasks.StartByEvent(ctx, in)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("start %s: %w", file.Spec.Name, err)
	}
	s.d.Stop(ctx, append(slices.Clip(out.Effects), task.Effect{Kind: task.Started, Task: out.Task.ID}))
	return out, nil
}

// armOf makes in a task of the arm caller belongs to: it takes the caller's arm run and home commit, and the caller's pin
// of its own repository and of each other repository the saved task file also names, as Task.Pins tells them.
func armOf(caller domain.Task, file domain.SpecFile, in *task.EventInput) error {
	named, err := domain.ResolveGrants(file.Spec.Forge, caller.Repo)
	if err != nil {
		return fmt.Errorf("the grants of %s: %w", file.Spec.Name, err)
	}
	pins := caller.Pins()
	in.ArmRun, in.HomeCommit, in.Commit = caller.ArmRun, caller.HomeCommit, pins[caller.Repo]
	for _, r := range named {
		if pin, ok := pins[r.Repo]; ok && r.Repo != caller.Repo {
			if in.Heads == nil {
				in.Heads = map[domain.Repo]domain.Commit{}
			}
			in.Heads[r.Repo] = pin
		}
	}
	return nil
}

// startPrompts are the prompts of the saved task spec a task starts on the event occ: filled with the inputs the start
// gave, with the text it gave after the prompt. Inputs the saved task does not allow, and a prompt that needs more than a
// repository, refuse the start.
func startPrompts(spec domain.TaskSpec, occ domain.Occurrence, start domain.TaskStartContext) (domain.Prompts, error) {
	prompts, err := spec.FillInputs(occ.Incoming.Payload, start.Inputs)
	var bad *domain.InputsError
	switch {
	case errors.As(err, &bad):
		return prompts, refusal("%s", bad.Error())
	case errors.Is(err, domain.ErrNoField):
		return prompts, refusal("the saved task %q needs more than a repository to start, so a task cannot start it", spec.Name)
	case err != nil:
		return prompts, fmt.Errorf("fill the prompt: %w", err)
	}
	if start.Input != "" {
		prompts.Prompt += "\n\n" + start.Input
	}
	return prompts, nil
}

// TaskReader reads the events of tasks that a task started for the screens: the task that asked for them.
type TaskReader struct{}

func (TaskReader) ReadEvent(ev domain.Event) (domain.EventText, bool) {
	var c domain.TaskStartContext
	if ev.Source != domain.TaskSource || json.Unmarshal(ev.Context, &c) != nil || c.Parent == "" {
		return domain.EventText{}, false
	}
	by := "task #" + string(c.Parent)
	return domain.EventText{Subject: "started by " + by, Starter: by, URL: "/tasks/" + string(c.Parent)}, true
}
