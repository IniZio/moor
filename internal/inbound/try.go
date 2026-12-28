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
	// TryByKey is the Try the person started with the key, or domain.ErrNotFound.
	TryByKey(ctx context.Context, by domain.Person, key string) (domain.HomeTry, error)
}

// SavedSpecs reads the saved versions of a spec and checks a text as Save checks it.
type SavedSpecs interface {
	VersionText(ctx context.Context, file string, n int) (string, error)
	Check(text string) (domain.TaskSpec, error)
}

// tryable refuses a Try the portal keeps none of, one that is not whole, and a home Try that TryHome refuses.
func (s *Service) tryable(ctx context.Context, in domain.TryStart) error {
	if s.d.Tries == nil {
		return domain.ErrRunUnsupported
	}
	if err := in.Check(); err != nil {
		return fmt.Errorf("try: %w", err)
	}
	refs, ok := in.Change.HomeChange()
	if !ok || s.d.TryHome == nil {
		return nil
	}
	if err := s.d.TryHome(ctx, refs); err != nil {
		return fmt.Errorf("try: %w", err)
	}
	return nil
}

// StartTry starts the tasks of the Try's plan. A start that fails ends the batch; the Try keeps the tasks already
// started, and the error says which start failed. A spec Try reads and checks both arms' specs before it starts any,
// and every Try reads the head of each default branch its tasks read before it starts any.
func (s *Service) StartTry(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error) {
	if err := s.tryable(ctx, in); err != nil {
		return 0, err
	}
	if kept, err := s.keptTry(ctx, in, by); kept != 0 || err != nil {
		return kept, err
	}
	return s.startArms(ctx, in, by, sight)
}

// startArms starts the tasks of a Try that is whole and has no kept twin, and keeps the Try.
func (s *Service) startArms(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error) {
	sent := in.Digest()
	arms, err := s.armsOf(ctx, &in, sight)
	if err != nil {
		return 0, fmt.Errorf("try: %w", err)
	}
	arms = withInputs(arms, in.Inputs)
	if err := s.armsStartable(ctx, arms, by, in.Inputs); err != nil {
		return 0, err
	}
	t := domain.HomeTry{TryStart: in, Sent: sent, By: by}
	var failed error
	run := &tryRun{events: map[string]domain.Occurrence{}}
	if err := s.preflight(ctx, in, arms, run, sight); err != nil {
		return 0, fmt.Errorf("try: %w", err)
	}
	for _, p := range in.Plan() {
		arm, err := arms(ctx, p.Arm)
		var out task.Outcome
		if err == nil {
			out, err = s.armOnce(ctx, arm, p.Case, run, by, sight)
		}
		if err != nil {
			failed = &domain.ArmStartError{Arm: p.Arm, Case: p.Case, Err: err}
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

// armsStartable refuses a Try before any of its tasks starts when an arm cannot start: its agent's key is not its
// starter's, or the inputs given do not fit it.
func (s *Service) armsStartable(ctx context.Context, arms func(context.Context, domain.TryArm) (tryArm, error), by domain.Person, inputs map[string]string) error {
	if err := s.armKeys(ctx, arms, by); err != nil {
		return err
	}
	return s.armInputs(ctx, arms, inputs)
}

// armKeys refuses a Try before any of its tasks starts when an arm runs an agent whose key its starter lacks.
func (s *Service) armKeys(ctx context.Context, arms func(context.Context, domain.TryArm) (tryArm, error), by domain.Person) error {
	if s.d.OwnKey == nil {
		return nil
	}
	for _, a := range domain.TryArms {
		arm, err := arms(ctx, a)
		if err != nil {
			return fmt.Errorf("try: %w", err)
		}
		if err := s.d.OwnKey(ctx, by, arm.file.Spec.Harness); err != nil {
			return err
		}
	}
	return nil
}

// withInputs gives every arm the inputs the Try was given, the same for both.
func withInputs(arms func(context.Context, domain.TryArm) (tryArm, error), given map[string]string) func(context.Context, domain.TryArm) (tryArm, error) {
	return func(ctx context.Context, name domain.TryArm) (tryArm, error) {
		arm, err := arms(ctx, name)
		arm.kind.inputs = given
		return arm, err
	}
}

// armInputs refuses a Try before any of its tasks starts when the inputs it was given cannot start an arm, as a Run
// with them would be refused.
func (s *Service) armInputs(ctx context.Context, arms func(context.Context, domain.TryArm) (tryArm, error), given map[string]string) error {
	for _, a := range domain.TryArms {
		arm, err := arms(ctx, a)
		if err != nil {
			return fmt.Errorf("try: %w", err)
		}
		if _, err := domain.ResolveInputs(arm.file.Spec.DispatchInputs(), given); err != nil {
			return fmt.Errorf("try: %w", err)
		}
	}
	return nil
}

// keptTry is the Try the person already started with the start's key, 0 for a start with no key or a key that has
// started none. A key whose Try was started with anything else refuses the start.
func (s *Service) keptTry(ctx context.Context, in domain.TryStart, by domain.Person) (domain.TryID, error) {
	if in.Key == "" {
		return 0, nil
	}
	kept, err := s.d.Tries.TryByKey(ctx, by, in.Key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("try of key: %w", err)
	case kept.Sent != in.Digest():
		return 0, &domain.BadTryError{Why: fmt.Sprintf("this key already started Try #%d with different values. Use a new key to start another", kept.ID), Arg: "key"}
	}
	return kept.ID, nil
}

// tryRun is what both arms of a Try share. Events holds each case's event, read once, so they check out one commit,
// and heads the commit each repository was read at when the Try was created.
type tryRun struct {
	events map[string]domain.Occurrence
	heads  map[domain.Repo]domain.Commit
}

// armOnce starts the arm's task on the case, on the commits the Try pinned for the repositories it reads.
func (s *Service) armOnce(ctx context.Context, arm tryArm, input string, run *tryRun, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	occ, err := s.armEvent(ctx, arm, input, run)
	if err != nil {
		return task.Outcome{}, err
	}
	if occ.Commit == "" {
		occ.Commit = run.heads[occ.Incoming.Repo]
	}
	arm.kind.heads = run.heads
	return s.startOn(ctx, arm.file, arm.kind, occ, by, sight)
}

// armEvent is the event of the case for the arm, read once for both arms.
func (s *Service) armEvent(ctx context.Context, arm tryArm, input string, run *tryRun) (domain.Occurrence, error) {
	key := fmt.Sprint(arm.file.Spec.On.PullRequest != nil, " ", input)
	occ, ok := run.events[key]
	if !ok {
		var err error
		if occ, err = s.runEvent(ctx, arm.file, strings.TrimSpace(input), arm.kind.inputs); err != nil {
			return occ, err
		}
		run.events[key] = occ
	}
	return occ, nil
}

// pinHeads reads, once, the head commit of the default branch of each repository a task of the Try reads at no commit
// its event gave: the repository it starts on and each one its spec grants a read of. Both arms then start on those
// commits, wherever the branches move after. A repository whose head cannot be read refuses the Try.
func (s *Service) pinHeads(ctx context.Context, in domain.TryStart, arms func(context.Context, domain.TryArm) (tryArm, error), run *tryRun, sight domain.Sight) error {
	run.heads = map[domain.Repo]domain.Commit{}
	if s.d.Branches == nil {
		return nil
	}
	for _, repo := range s.pinnables(ctx, in, arms, run, sight) {
		if _, ok := run.heads[repo]; ok {
			continue
		}
		head, err := s.d.Branches.DefaultCommit(ctx, repo)
		switch {
		case err != nil:
			return &domain.BadTryError{Why: fmt.Sprintf("the default branch of %s could not be read: %v", repo, err)}
		case head == "":
			return &domain.BadTryError{Why: fmt.Sprintf("the default branch of %s has no commit to start on", repo)}
		}
		run.heads[repo] = head
	}
	return nil
}

// pinnables is the repositories the tasks of the Try's arms read at no commit of their own, in the order its plan reads them.
func (s *Service) pinnables(ctx context.Context, in domain.TryStart, arms func(context.Context, domain.TryArm) (tryArm, error), run *tryRun, sight domain.Sight) []domain.Repo {
	var repos []domain.Repo
	for _, name := range domain.TryArms {
		arm, err := arms(ctx, name)
		if err != nil {
			continue
		}
		for _, input := range in.Cases {
			repos = append(repos, s.pinnable(ctx, arm, input, run, sight)...)
		}
	}
	return repos
}

// pinnable is the repositories the arm's task on the case reads at no commit of its own: the one it starts on, unless
// its event names a commit, and each other one its spec grants a read of. A case that cannot be read, or whose
// repository its starter could not start on, gives none, and is left to its start to refuse.
func (s *Service) pinnable(ctx context.Context, arm tryArm, input string, run *tryRun, sight domain.Sight) []domain.Repo {
	occ, err := s.armEvent(ctx, arm, input, run)
	repo := occ.Incoming.Repo
	if err != nil || s.allowed(ctx, arm.file.Spec, repo) != nil || sight.StartRefusal(repo) != "" {
		return nil
	}
	var repos []domain.Repo
	if occ.Commit == "" {
		repos = append(repos, repo)
	}
	granted, _ := domain.ResolveGrants(arm.file.Spec.Forge, repo)
	for _, g := range granted {
		if g.Repo != repo && domain.ScopeOf(g.Actions).Contents != "" {
			repos = append(repos, g.Repo)
		}
	}
	return repos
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

// armsOf gives the spec each arm runs. A Try of the home alone reads the spec at the arm's home ref as each task starts; a
// Try of the saved task reads both arms now, names its baseline on in, runs each arm at its home ref when the Try
// names one, and refuses an arm that grants what sight could not start a task on.
func (s *Service) armsOf(ctx context.Context, in *domain.TryStart, sight domain.Sight) (func(context.Context, domain.TryArm) (tryArm, error), error) {
	saved, ok := in.Change.SavedChange()
	if !ok {
		refs, _ := in.Change.HomeChange()
		return s.homeArms(ctx, in.Spec, refs)
	}
	cand, base, change, err := s.specArms(ctx, in.Spec, saved)
	if err == nil {
		err = s.atHomeRefs(ctx, in.Spec, change.AtHome, &cand, &base)
	}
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

func (s *Service) homeArms(ctx context.Context, spec string, refs domain.HomeRefs) (func(context.Context, domain.TryArm) (tryArm, error), error) {
	var newest domain.Commit
	if refs.BaseRef == "" {
		var err error
		if newest, err = s.tryHome(ctx); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, arm domain.TryArm) (tryArm, error) {
		file, err := s.specOn(ctx, spec, domain.RunOn{HomeRef: refs.At(arm)})
		if refs.At(arm) == "" && newest != "" {
			file.Commit = newest
		}
		return tryArm{file: file, kind: runKind{measured: true}}, err
	}, nil
}

// tryHome is the home's newest commit, empty for a home that is no repository. Both arms compare only on one home, so
// a Try whose home cannot be read is refused.
func (s *Service) tryHome(ctx context.Context) (domain.Commit, error) {
	if s.d.NewestHome == nil {
		return "", nil
	}
	commit, err := s.d.NewestHome(ctx)
	if err != nil {
		return "", &domain.BadTryError{Why: fmt.Sprintf("the newest commit of the organisation home could not be read: %v", err)}
	}
	return commit, nil
}

// specArms reads the candidate and the baseline of a spec Try over the live saved spec, which gives both arms
// everything but the spec: its file, home commit and name. A draft candidate is a draft of the live spec.
func (s *Service) specArms(ctx context.Context, name string, c domain.SpecVersions) (cand, base tryArm, _ domain.SpecVersions, _ error) {
	live, err := s.specOn(ctx, name, domain.RunOn{})
	if errors.Is(err, domain.ErrNoSpec) {
		return cand, base, c, &domain.BadTryError{Why: name + " has no live version to try against"}
	}
	if err != nil {
		return cand, base, c, err
	}
	newest, err := s.tryHome(ctx)
	if err != nil {
		return cand, base, c, err
	}
	if newest != "" {
		live.Commit = newest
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
