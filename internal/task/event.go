package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// EventInput starts a task for a spec's event. ID is only used when the key is new. By names the person
// who ran the spec by hand. CancelInProgress is the spec's setting: only then does a newer event supersede.
type EventInput struct {
	ID               domain.TaskID
	Repo             domain.Repo
	Spec             domain.Spec
	HomeCommit       domain.Commit
	Event            domain.Event
	Ref              string
	Commit           domain.Commit
	Prompt           string
	ReviewPrompt     string
	By               domain.Person
	TokenOwner       domain.Person
	CancelInProgress bool
	DraftOf          domain.SpecName
	// Harness names the launcher; empty takes the settings' default.
	Harness string
	// Model is the model Harness runs on, empty for the launcher's own choice.
	Model string
	// Boxes is how many Boxes the spec's tasks hold at once, 0 when it does not say.
	Boxes int
	// Forge is the spec's permissions.forge entries.
	Forge []domain.ForgeGrant
	// SpecVersion is the saved version of Spec the task starts from, 0 for a spec read from the home.
	SpecVersion int
	// Heads fixes the commit the task reads each repository its spec grants, other than Repo, at.
	Heads map[domain.Repo]domain.Commit
	// ArmRun is the id of the task a Try started, which is the task's own id for that task, and empty for a task no Try measures.
	// A task with one gets its event's group with the Try's ending, so it supersedes no real task and none supersedes it.
	ArmRun domain.TaskID
	// ByPerson and Parent are the task's domain.StartedFrom with By.
	ByPerson bool
	Parent   *domain.Task
}

// StartByEvent makes a waiting task, then supersedes the older live tasks of its group when the
// spec says so. The same key finds the existing task and finishes any supersede that a crash left undone.
func (s *Service) StartByEvent(ctx context.Context, in EventInput) (Outcome, error) {
	t, err := eventTask(in)
	if err != nil {
		return Outcome{}, err
	}
	joins := in.ID
	if t.Measured() {
		joins = ""
	}
	if t.Harness, t.Experiments, err = s.harnessOf(ctx, in.Harness, joins); err != nil {
		return Outcome{}, err
	}
	if err := s.ownKey(ctx, t); err != nil {
		return Outcome{}, err
	}
	if err := s.admit(ctx, t.Repo); err != nil {
		return Outcome{}, err
	}
	var out Outcome
	err = s.retry(fmt.Sprintf("start %s", t.ID), func() error {
		var err error
		out, err = s.startEvented(ctx, t, in.CancelInProgress)
		return err
	}, domain.ErrExists)
	return out, err
}

func eventTask(in EventInput) (domain.Task, error) {
	ev, sp := in.Event, in.Spec
	if in.ID == "" || !in.Repo.Complete() || sp.Name == "" || sp.File == "" || ev.Source == "" || ev.Group == "" || ev.Rev == "" {
		return domain.Task{}, fmt.Errorf("%w: an event task needs an id, a repository, a spec name and file, a source, a group and a rev", ErrBadInput)
	}
	ev.Context = bytes.Clone(ev.Context)
	if in.ArmRun != "" {
		ev.Group = ev.Group.ForTry(in.ArmRun)
	}
	startedBy := domain.EventPerson(ev.Source)
	if in.By != "" {
		startedBy = in.By
	}
	repos, err := domain.ResolveGrants(in.Forge, in.Repo)
	if err != nil {
		return domain.Task{}, fmt.Errorf("task %s: %w", in.ID, err)
	}
	for i := range repos {
		if repos[i].Repo != in.Repo {
			repos[i].Commit = in.Heads[repos[i].Repo]
		}
	}
	return domain.Task{
		ID: in.ID, Repo: in.Repo, Prompt: in.Prompt, ReviewPrompt: in.ReviewPrompt,
		StartedBy: startedBy, Spec: &sp, HomeCommit: in.HomeCommit, DraftOf: in.DraftOf, Event: &ev, TokenOwner: in.TokenOwner, State: domain.Queued,
		Ref: in.Ref, Commit: in.Commit, Harness: in.Harness, Model: in.Model, Boxes: in.Boxes, Repos: repos, SpecVersion: in.SpecVersion, ArmRun: in.ArmRun,
		PersonWaits: domain.StartedFrom{By: in.By, ByPerson: in.ByPerson, Parent: in.Parent}.PersonWaits(),
	}, nil
}

// startedReason is the first state row's reason: the person's Run, or an event with nobody behind it.
func startedReason(t domain.Task) string {
	switch {
	case t.DraftOf != "":
		return "started by " + string(t.StartedBy) + " with Try"
	case t.RunByHand():
		return "started by " + string(t.StartedBy) + " with Run"
	}
	return "started by event"
}

func (s *Service) startEvented(ctx context.Context, t domain.Task, cancelInProgress bool) (Outcome, error) {
	e := s.env(ctx)
	existing, found, err := s.find(ctx, t)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Task: existing}
	if !found {
		if t.CreatedAt, err = s.createdAfterLive(ctx, t, e.now); err != nil {
			return Outcome{}, err
		}
		if out, err = s.commit(ctx, e, decision{task: t, rows: []row{createdRow(startedReason(t))}}, true); err != nil {
			return Outcome{}, err
		}
	}
	if !cancelInProgress {
		return out, nil
	}
	older, err := s.supersedeOlder(ctx, out.Task)
	out.merge(older)
	return out, err
}

// createdAfterLive keeps creation times in arrival order within a group, which is what "older" means.
func (s *Service) createdAfterLive(ctx context.Context, t domain.Task, now time.Time) (time.Time, error) {
	live, err := s.groupOf(ctx, t)
	if err != nil {
		return time.Time{}, err
	}
	for _, l := range live {
		if !now.After(l.CreatedAt) {
			now = l.CreatedAt.Add(time.Nanosecond)
		}
	}
	return now, nil
}

func (s *Service) groupOf(ctx context.Context, t domain.Task) ([]domain.Task, error) {
	live, err := s.store.LiveInGroup(ctx, t.Repo, t.Spec.Name, t.Event.Source, t.Event.Group)
	if err != nil {
		return nil, fmt.Errorf("list live tasks of %s: %w", t.Event.Group, err)
	}
	return live, nil
}

func (s *Service) supersedeOlder(ctx context.Context, t domain.Task) (Outcome, error) {
	live, err := s.groupOf(ctx, t)
	if err != nil {
		return Outcome{}, err
	}
	var out Outcome
	for _, old := range live {
		if old.ID == t.ID || !old.CreatedAt.Before(t.CreatedAt) {
			continue
		}
		o, err := s.apply(ctx, old.ID, supersede(t.Event.Rev))
		if errors.Is(err, domain.ErrRefused) {
			continue
		}
		if err != nil {
			return Outcome{}, err
		}
		out.merge(o)
	}
	return out, nil
}

func supersede(rev domain.Revision) decide {
	return func(_ context.Context, e env, t domain.Task) (decision, error) {
		return e.run(t, op{
			signal: domain.NewerRev, settled: []domain.State{domain.Superseded},
			reason: newerRev + string(rev), effects: func(t domain.Task) []Effect {
				return append(stopJob(t), Effect{Kind: Superseded, Task: t.ID})
			},
		})
	}
}

const newerRev = "newer rev "

// SupersededBy reads the rev that superseded a task from the reason of its move to superseded.
func SupersededBy(reason string) (domain.Revision, bool) {
	rev, ok := strings.CutPrefix(reason, newerRev)
	return domain.Revision(rev), ok && rev != ""
}

// inputDiffs names each input of a start in which a and b differ, so a start that finds its id taken can say what by.
func inputDiffs(a, b domain.Task) []string {
	var out []string
	for _, c := range []struct {
		name string
		same bool
	}{
		{"repository", a.Repo == b.Repo},
		{"prompt", a.Prompt == b.Prompt},
		{"review prompt", a.ReviewPrompt == b.ReviewPrompt},
		{"starter", a.StartedBy == b.StartedBy},
		{"token owner", a.TokenOwner == b.TokenOwner},
		{"ref", a.Ref == b.Ref},
		{"commit", a.Commit == b.Commit},
		{"spec", sameSpec(a.Spec, b.Spec)},
		{"event", sameEvent(a.Event, b.Event)},
		{"harness", a.Harness == b.Harness},
		{"boxes", a.Boxes == b.Boxes},
		{"GitHub access", sameGrants(a.Repos, b.Repos)},
		{"host", a.Host == b.Host},
		{"prepare", samePrepare(a.Prepare, b.Prepare)},
	} {
		if !c.same {
			out = append(out, c.name)
		}
	}
	return out
}

func sameGrants(a, b []domain.TaskRepo) bool {
	return slices.EqualFunc(a, b, func(x, y domain.TaskRepo) bool {
		return x.Repo == y.Repo && x.Commit == y.Commit && slices.Equal(slices.Sorted(slices.Values(x.Actions)), slices.Sorted(slices.Values(y.Actions)))
	})
}

func samePrepare(a, b *domain.Prepare) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func sameSpec(a, b *domain.Spec) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameEvent(a, b *domain.Event) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Source == b.Source && a.Group == b.Group && a.Rev == b.Rev && bytes.Equal(a.Context, b.Context)
}
