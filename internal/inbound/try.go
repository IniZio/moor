package inbound

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Tries keeps a started Try.
type Tries interface {
	AddTry(ctx context.Context, t domain.HomeTry) (domain.TryID, error)
}

// SavedSpecs reads the saved versions of a spec and checks a text as Save checks it.
type SavedSpecs interface {
	VersionText(ctx context.Context, file string, n int) (string, error)
	Check(text string) (domain.TaskSpec, error)
}

// errSpecTryOff refuses a spec Try while saved tasks are read from the home, which keeps no versions.
var errSpecTryOff = &domain.BadTryError{Why: "Try on versions needs saved tasks read from moor"}

// tryable refuses a Try the portal keeps none of, one that is not whole, and a home Try that TryHome refuses.
func (s *Service) tryable(ctx context.Context, in domain.TryStart) error {
	if s.d.Tries == nil {
		return domain.ErrRunUnsupported
	}
	if err := in.Check(); err != nil {
		return fmt.Errorf("try: %w", err)
	}
	refs, ok := in.Change.(domain.HomeRefs)
	if !ok || s.d.TryHome == nil {
		return nil
	}
	if err := s.d.TryHome(ctx, refs); err != nil {
		return fmt.Errorf("try: %w", err)
	}
	return nil
}

// StartTry starts the tasks of the Try's plan. A start that fails ends the batch; the Try keeps the tasks already
// started, and the error says which start failed. A spec Try reads and checks both arms' specs before it starts any.
func (s *Service) StartTry(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error) {
	if err := s.tryable(ctx, in); err != nil {
		return 0, err
	}
	arms, err := s.armsOf(ctx, &in, sight)
	if err != nil {
		return 0, fmt.Errorf("try: %w", err)
	}
	t := domain.HomeTry{TryStart: in, By: by}
	var failed error
	events := map[string]domain.Occurrence{}
	for _, p := range in.Plan() {
		arm, err := arms(ctx, p.Arm)
		var out task.Outcome
		if err == nil {
			out, err = s.armOnce(ctx, arm, p.Case, events, by, sight)
		}
		if err != nil {
			failed = fmt.Errorf("start %s of %s: %w", p.Arm, p.Case, err)
			break
		}
		p.Task = out.Task.ID
		t.Tasks = append(t.Tasks, p)
	}
	if len(t.Tasks) == 0 {
		return 0, failed
	}
	id, err := s.d.Tries.AddTry(context.WithoutCancel(ctx), t)
	if err != nil {
		return 0, errors.Join(failed, fmt.Errorf("keep the try: %w", err))
	}
	return id, failed
}

// armOnce starts the arm's task on the case. The case's event is read once for both arms, so they check out one commit.
func (s *Service) armOnce(ctx context.Context, arm tryArm, input string, events map[string]domain.Occurrence, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	key := fmt.Sprint(arm.file.Spec.On.PullRequest != nil, " ", input)
	occ, ok := events[key]
	if !ok {
		var err error
		if occ, err = s.runEvent(ctx, arm.file, strings.TrimSpace(input)); err != nil {
			return task.Outcome{}, err
		}
		events[key] = occ
	}
	return s.startOn(ctx, arm.file, arm.kind, occ, by, sight)
}

// tryArm is the spec an arm's task starts from and how. A bounded arm runs a spec other than the live one, so its
// grants must be ones its starter could make.
type tryArm struct {
	file    domain.SpecFile
	kind    runKind
	bounded bool
}

// grantRefusal refuses a bounded arm whose spec, run on input, grants an action on a repository its starter, who
// sees with sight, could not start a task on. An input that names no repository is left to the start to refuse.
func grantRefusal(arm tryArm, input string, sight domain.Sight) error {
	repo, err := domain.ParseRepoLink(input)
	if !arm.bounded || err != nil {
		return nil
	}
	repos, err := domain.ResolveGrants(arm.file.Spec.Forge, repo)
	if err != nil {
		return fmt.Errorf("the grants of %s: %w", arm.file.Spec.Name, err)
	}
	changes := make([]domain.GrantChange, len(repos))
	for i, r := range repos {
		changes[i] = domain.GrantChange{Repo: r.Repo, Added: r.Actions}
	}
	if why := domain.GrantRefusal(changes, sight); why != "" {
		return &domain.CannotActError{Why: why}
	}
	return nil
}

// armsOf gives the spec each arm runs. A home Try reads the spec at the arm's home ref as each task starts; a spec Try
// reads both arms now, names its baseline on in, and refuses an arm that grants what sight could not start a task on.
func (s *Service) armsOf(ctx context.Context, in *domain.TryStart, sight domain.Sight) (func(context.Context, domain.TryArm) (tryArm, error), error) {
	if refs, ok := in.Change.(domain.HomeRefs); ok {
		return func(ctx context.Context, arm domain.TryArm) (tryArm, error) {
			file, err := s.specOn(ctx, in.Spec, domain.RunOn{HomeRef: refs.At(arm)})
			return tryArm{file: file, kind: runKind{measured: true}}, err
		}, nil
	}
	cand, base, change, err := s.specArms(ctx, in.Spec, in.Change.(domain.SpecVersions))
	if err != nil {
		return nil, err
	}
	in.Change = change
	for _, input := range in.Cases {
		if err := errors.Join(grantRefusal(cand, input, sight), grantRefusal(base, input, sight)); err != nil {
			return nil, err
		}
	}
	return func(_ context.Context, arm domain.TryArm) (tryArm, error) {
		if arm == domain.ArmCand {
			return cand, nil
		}
		return base, nil
	}, nil
}

// specArms reads the candidate and the baseline of a spec Try over the live saved spec, which gives both arms
// everything but the spec: its file, home commit and name. A draft candidate is a draft of the live spec.
func (s *Service) specArms(ctx context.Context, name string, c domain.SpecVersions) (cand, base tryArm, _ domain.SpecVersions, _ error) {
	if s.d.Saved == nil {
		return cand, base, c, errSpecTryOff
	}
	live, err := s.specOn(ctx, name, domain.RunOn{})
	if errors.Is(err, domain.ErrNoSpec) {
		return cand, base, c, &domain.BadTryError{Why: name + " has no live version to try against"}
	}
	if err != nil {
		return cand, base, c, err
	}
	if live.Version == 0 {
		return cand, base, c, errSpecTryOff
	}
	if c, err = c.Over(live.Version); err != nil {
		return cand, base, c, fmt.Errorf("over v%d: %w", live.Version, err)
	}
	base = tryArm{kind: runKind{measured: true}, bounded: c.Base != live.Version}
	if base.file, err = s.atVersion(ctx, live, c.Base); err != nil {
		return cand, base, c, err
	}
	if c.Text == "" {
		cand = tryArm{kind: runKind{measured: true}, bounded: true}
		cand.file, err = s.atVersion(ctx, live, c.Version)
		return cand, base, c, err
	}
	cand, err = s.draftArm(ctx, live, c)
	return cand, base, c, err
}

// draftArm is the candidate of a draft over live, refused when its text is the baseline's.
func (s *Service) draftArm(ctx context.Context, live domain.SpecFile, c domain.SpecVersions) (tryArm, error) {
	cand := tryArm{file: live, kind: runKind{measured: true, draftOf: live.Spec.Name}, bounded: true}
	cand.file.Version = 0
	var err error
	if cand.file.Spec, err = s.d.Saved.Check(c.Text); err != nil {
		return cand, fmt.Errorf("the candidate: %w", err)
	}
	base, err := s.d.Saved.VersionText(ctx, live.File, c.Base)
	if err != nil {
		return cand, fmt.Errorf("v%d of %s: %w", c.Base, live.File, err)
	}
	if strings.TrimSpace(base) == strings.TrimSpace(c.Text) {
		return cand, &domain.BadTryError{Why: fmt.Sprintf("the draft is the text of v%d", c.Base)}
	}
	return cand, nil
}

// atVersion is the live spec's file at saved version n.
func (s *Service) atVersion(ctx context.Context, live domain.SpecFile, n int) (domain.SpecFile, error) {
	text, err := s.d.Saved.VersionText(ctx, live.File, n)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return live, &domain.BadTryError{Why: fmt.Sprintf("%s has no v%d", live.Spec.Name, n)}
	case err != nil:
		return live, fmt.Errorf("v%d of %s: %w", n, live.File, err)
	case text == "":
		return live, &domain.BadTryError{Why: fmt.Sprintf("v%d of %s deletes it", n, live.Spec.Name)}
	}
	if live.Spec, err = s.d.Saved.Check(text); err != nil {
		return live, fmt.Errorf("v%d of %s: %w", n, live.File, err)
	}
	live.Version = n
	return live, nil
}
