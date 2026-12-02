package inbound

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Run starts the task of one spec by hand, as the spec's own event would have. For a spec with a pull request event
// the input is a pull request link, and the task is the one its webhook would start. For any other spec it is a
// repository, written host/owner/name or owner/name or as a link to it or to one of its pull requests, and the event is the one a schedule makes, less the cron. The
// spec states one difference: the duplicate key does not apply, so a Run on a commit that a task already covers
// starts another. The event's revision therefore also names the Run. It records the person as the one who started
// it, and lets the task use their own model token. Every saved spec runs, whatever its events.
func (s *Service) Run(ctx context.Context, spec, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	return s.RunWith(ctx, spec, input, domain.RunOn{}, by, sight)
}

// RunWith is Run with the person's picks of RunOn.
func (s *Service) RunWith(ctx context.Context, spec, input string, on domain.RunOn, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	list := s.d.Specs.TaskSpecs
	if on.HomeRef != "" {
		if s.d.SpecsAt == nil {
			return task.Outcome{}, domain.ErrRunUnsupported
		}
		list = func(ctx context.Context) ([]domain.SpecFile, error) { return s.d.SpecsAt(ctx, on.HomeRef) }
	}
	file, err := s.savedIn(ctx, list, func(f domain.SpecFile) bool { return f.Valid() && string(f.Spec.Name) == spec })
	if err != nil {
		return task.Outcome{}, fmt.Errorf("%w: %q", err, spec)
	}
	if on.Harness != "" {
		file.Spec.Harness = on.Harness
	}
	return s.once(ctx, file, "", input, by, sight)
}

// Try starts one task from a spec's unsaved text, which draft holds, as Run starts a saved spec. The home must hold
// a file at draft's path; the task is a draft of the spec saved there. A draft supersedes nothing and answers no event.
func (s *Service) Try(ctx context.Context, draft domain.SpecFile, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	saved, err := s.saved(ctx, func(f domain.SpecFile) bool { return f.File == draft.File && strings.HasPrefix(f.File, "tasks/") })
	if err != nil {
		return task.Outcome{}, fmt.Errorf("%w: %q", err, draft.File)
	}
	of := draft.Spec.Name
	if saved.Valid() {
		of = saved.Spec.Name
	}
	draft.Commit = saved.Commit
	return s.once(ctx, draft, of, input, by, sight)
}

// once starts the one task of a Run, or of a Try when draftOf names the saved spec.
func (s *Service) once(ctx context.Context, file domain.SpecFile, draftOf domain.SpecName, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	occ, err := s.runEvent(ctx, file, strings.TrimSpace(input))
	if err != nil {
		return task.Outcome{}, err
	}
	if err := s.allowed(ctx, file.Spec, occ.Incoming.Repo); err != nil {
		return task.Outcome{}, err
	}
	if why := sight.StartRefusal(occ.Incoming.Repo); why != "" {
		return task.Outcome{}, &domain.CannotActError{Why: why}
	}
	occ.Actor = string(by)
	prompts, err := file.Spec.Fill(occ.Incoming.Payload, nil)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("fill the prompt: %w", err)
	}
	id, err := s.d.Numbers.NextTaskID(ctx)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("task number: %w", err)
	}
	occ.Event.Rev = runRev(occ.Event.Rev, id)
	in := eventInput(id, &occ, file, prompts, by)
	if in.DraftOf = draftOf; draftOf != "" {
		in.CancelInProgress = false
	}
	out, err := s.d.Tasks.StartByEvent(ctx, in)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("start %s: %w", file.Spec.Name, err)
	}
	s.d.Stop(context.WithoutCancel(ctx), out.Effects)
	return out, nil
}

// runEvent reads what a person gave Run into the event it stands for.
func (s *Service) runEvent(ctx context.Context, file domain.SpecFile, input string) (domain.Occurrence, error) {
	if file.Spec.On.PullRequest != nil {
		occ, err := s.d.Link.Occurrence(ctx, input)
		if err != nil {
			return occ, fmt.Errorf("read the link: %w", err)
		}
		return occ, nil
	}
	repo, err := domain.ParseRepoLink(input)
	if err != nil {
		return domain.Occurrence{}, fmt.Errorf("read the repository: %w", err)
	}
	return s.repoEvent(ctx, file, repo, "", "")
}

// runRev is the revision of a Run: the event's own, such as the head commit, with the Run's task after it.
func runRev(rev domain.Revision, id domain.TaskID) domain.Revision {
	if rev == "" {
		return domain.Revision("run-" + string(id))
	}
	return rev + domain.Revision("+run-"+string(id))
}

// saved is the file of the team's home that is, or ErrNoSpec.
func (s *Service) saved(ctx context.Context, is func(domain.SpecFile) bool) (domain.SpecFile, error) {
	return s.savedIn(ctx, s.d.Specs.TaskSpecs, is)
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
