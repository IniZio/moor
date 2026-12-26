package inbound

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Run starts the task of one spec by hand, as the spec's own event would have. For a spec with a pull request event
// the input is a pull request link, and the task is the one its webhook would start. For any other spec, and for a
// spec with a pull request event that is also started by hand, an input that is no pull request link is a
// repository, refused as no link when the spec's prompt cannot be filled without a pull request, written host/owner/name or owner/name or as a link to it or to one of its pull requests, and the event is the one a schedule makes, less the cron. The
// spec states one difference: the duplicate key does not apply, so a Run on a commit that a task already covers
// starts another. The event's revision therefore also names the Run. It records the person as the one who started
// it, and lets the task use their own model token. Every saved spec runs, whatever its events.
func (s *Service) Run(ctx context.Context, spec, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	return s.RunWith(ctx, spec, input, domain.RunOn{}, by, sight)
}

// RunWith is Run with the person's picks of RunOn.
func (s *Service) RunWith(ctx context.Context, spec, input string, on domain.RunOn, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	file, err := s.specOn(ctx, spec, on)
	if err != nil {
		return task.Outcome{}, err
	}
	if on.HomeRef == "" {
		specs := []domain.SpecFile{file}
		s.startAtNewest(ctx, specs)
		file = specs[0]
	}
	return s.once(ctx, file, runKind{inputs: on.Inputs}, input, by, sight)
}

// specOn is the saved spec as RunOn picks it.
func (s *Service) specOn(ctx context.Context, spec string, on domain.RunOn) (domain.SpecFile, error) {
	list := s.d.Specs.TaskSpecs
	if on.HomeRef != "" {
		if s.d.SpecsAt == nil {
			return domain.SpecFile{}, domain.ErrRunUnsupported
		}
		list = func(ctx context.Context) ([]domain.SpecFile, error) { return s.d.SpecsAt(ctx, on.HomeRef) }
	}
	file, err := s.savedIn(ctx, list, func(f domain.SpecFile) bool { return f.Valid() && string(f.Spec.Name) == spec })
	if err != nil {
		return file, fmt.Errorf("%w: %q", err, spec)
	}
	if on.Harness != "" && on.Harness != file.Spec.Harness {
		file.Spec.Harness, file.Spec.Model = on.Harness, ""
	}
	return file, nil
}

// runKind is what sets a task apart from a plain Run. A draft names the saved spec its text is of. A measured task,
// one a Try starts, is a piece of work of its own, so it supersedes no task and no task supersedes it, and it reads
// each repository in heads, other than its own, at the commit heads gives. Inputs are the saved task's inputs the
// person gave by name, which the task's event keeps.
type runKind struct {
	draftOf  domain.SpecName
	measured bool
	heads    map[domain.Repo]domain.Commit
	inputs   map[string]string
}

// once starts the one task of a Run, or of a Try as kind says.
func (s *Service) once(ctx context.Context, file domain.SpecFile, kind runKind, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	occ, err := s.runEvent(ctx, file, strings.TrimSpace(input), kind.inputs)
	if err != nil {
		return task.Outcome{}, err
	}
	return s.startOn(ctx, file, kind, occ, by, sight)
}

// startOn starts the task of file on the event occ, which a person's input gave.
func (s *Service) startOn(ctx context.Context, file domain.SpecFile, kind runKind, occ domain.Occurrence, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	in, err := s.eventStart(ctx, file, kind, occ, by, sight)
	if err != nil {
		return task.Outcome{}, err
	}
	id, err := s.d.Numbers.NextTaskID(ctx)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("task number: %w", err)
	}
	s.number(&in, id, kind)
	out, err := s.d.Tasks.StartByEvent(ctx, in)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("start %s: %w", file.Spec.Name, err)
	}
	s.d.Stop(context.WithoutCancel(ctx), append(slices.Clip(out.Effects), task.Effect{Kind: task.Started, Task: out.Task.ID}))
	return out, nil
}

// eventStart is the input of the task of file on the event occ, which a person's input gave, still to be numbered.
func (s *Service) eventStart(ctx context.Context, file domain.SpecFile, kind runKind, occ domain.Occurrence, by domain.Person, sight domain.Sight) (task.EventInput, error) {
	if err := s.allowed(ctx, file.Spec, occ.Incoming.Repo); err != nil {
		return task.EventInput{}, err
	}
	if why := sight.StartRefusal(occ.Incoming.Repo); why != "" {
		return task.EventInput{}, &domain.CannotActError{Why: why}
	}
	occ.Actor = string(by)
	prompts, err := file.Spec.FillInputs(occ.Incoming.Payload, kind.inputs)
	if err != nil {
		return task.EventInput{}, fmt.Errorf("fill the prompt: %w", err)
	}
	if occ.Event.Context, err = domain.WithInputs(occ.Event.Context, kind.inputs); err != nil {
		return task.EventInput{}, err //nolint:wrapcheck // the domain's own words
	}
	in := eventInput("", &occ, file, prompts, by)
	in.Heads = kind.heads
	if in.DraftOf = kind.draftOf; kind.draftOf != "" || kind.measured {
		in.CancelInProgress = false
	}
	return in, nil
}

// number gives in the task id, which also names the Run in its event's revision, and a measured task its Try.
func (s *Service) number(in *task.EventInput, id domain.TaskID, kind runKind) {
	in.ID, in.Event.Rev = id, runRev(in.Event.Rev, id)
	if kind.measured {
		in.ArmRun = id
		s.pinHome(in)
	}
}

// pinHome makes the home commit of a task a Try measures the pin of the home repository, in place of the head of its default
// branch, also when the pins held none. The arm's copy of the home then starts where its saved tasks and skills were
// read, which a branch of the home may be alone. A task on the home repository itself keeps its own commit.
func (s *Service) pinHome(in *task.EventInput) {
	home := s.d.HomeRepo
	if !home.Complete() || home == in.Repo || in.HomeCommit == "" {
		return
	}
	in.Heads = maps.Clone(in.Heads)
	if in.Heads == nil {
		in.Heads = map[domain.Repo]domain.Commit{}
	}
	in.Heads[home] = in.HomeCommit
}

// runEvent reads what a person gave Run into the event it stands for, with the inputs they gave by name.
func (s *Service) runEvent(ctx context.Context, file domain.SpecFile, input string, inputs map[string]string) (domain.Occurrence, error) {
	if file.Spec.On.PullRequest == nil {
		repo, err := domain.ParseRepoLink(input)
		if err != nil {
			return domain.Occurrence{}, fmt.Errorf("read the repository: %w", err)
		}
		return s.repoEvent(ctx, file, repo, "", "")
	}
	occ, err := s.d.Link.Occurrence(ctx, input)
	switch {
	case err == nil:
		return occ, nil
	case file.Spec.On.WorkflowDispatch != nil && errors.Is(err, domain.ErrBadLink):
		return s.repoForLink(ctx, file, input, inputs)
	}
	return occ, fmt.Errorf("read the link: %w", err)
}

// repoForLink reads the input of a pull request spec started by hand, which is no pull request link, as a
// repository. A prompt that cannot be filled without a pull request still asks for a link.
func (s *Service) repoForLink(ctx context.Context, file domain.SpecFile, input string, inputs map[string]string) (domain.Occurrence, error) {
	repo, err := domain.ParseRepoLink(input)
	if err != nil {
		return domain.Occurrence{}, fmt.Errorf("%w: %q: %w", domain.ErrBadRunInput, input, err)
	}
	occ, err := s.repoEvent(ctx, file, repo, "", "")
	if err != nil {
		return occ, err
	}
	if _, err := file.Spec.FillInputs(occ.Incoming.Payload, inputs); errors.Is(err, domain.ErrNoField) {
		return domain.Occurrence{}, fmt.Errorf("read the link: %w: %q is a repository and the prompt needs a pull request: %w", domain.ErrBadLink, input, err)
	}
	return occ, nil
}

// runRev is the revision of a Run: the event's own, such as the head commit, with the Run's task after it.
func runRev(rev domain.Revision, id domain.TaskID) domain.Revision {
	if rev == "" {
		return domain.Revision("run-" + string(id))
	}
	return rev + domain.Revision("+run-"+string(id))
}

func (s *Service) savedIn(ctx context.Context, list func(context.Context) ([]domain.SpecFile, error), is func(domain.SpecFile) bool) (domain.SpecFile, error) {
	files, err := list(ctx)
	if err != nil {
		return domain.SpecFile{}, fmt.Errorf("task specs: %w", err)
	}
	i := slices.IndexFunc(files, is)
	if i < 0 {
		return domain.SpecFile{}, domain.ErrNoSpec
	}
	return files[i], nil
}

// allowed refuses a repository that Settings does not list, or that the spec's own repositories leave out.
func (s *Service) allowed(ctx context.Context, spec domain.TaskSpec, repo domain.Repo) error {
	listed, err := s.d.Allowed.Allowed(ctx)
	if err != nil {
		return fmt.Errorf("allowed repositories: %w", err)
	}
	switch {
	case !slices.Contains(listed, repo):
		return &domain.NotAllowedError{Repo: repo}
	case len(spec.Repositories) > 0 && !slices.Contains(spec.Repositories, repo):
		return &domain.NotAllowedError{Repo: repo, BySpec: true}
	}
	return nil
}
