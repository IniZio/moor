package task

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// StartInput starts a task for a person from a plain prompt. ID comes from the caller, so a
// retried request names the same task. A task with no review prompt ends on its first publish.
type StartInput struct {
	ID           domain.TaskID
	Repo         domain.Repo
	Prompt       string
	ReviewPrompt string
	Ref          string
	By           domain.Person
	// Harness names the launcher; empty takes the settings' default.
	Harness string
	// Forge is what the person let the task do, "." for its repository, none when empty.
	Forge []domain.ForgeGrant
	// RepoDefault is a start where the person picked no access: the task takes what the repository's settings give
	// prompts, or read when they give none. Forge is then not read.
	RepoDefault bool
	// OwnsNoRepo says the task is a chat thread with no repository of its own: Repo is then the organisation home, whose
	// settings do not govern it, and Forge and RepoDefault are not read. Only the start of a RouteThread mention sets it,
	// and the task it makes stores the fact.
	OwnsNoRepo bool
	// Among are the repositories a task that owns no repository may reach, each with what its settings give prompts, and
	// the prompt lists them. It may be empty, and is read only with OwnsNoRepo.
	Among []domain.Repo
	// Known are the repositories moor knows, which a task that owns no repository and may reach none is told by name.
	Known []domain.Repo
	// Said is the line written outside moor that started the task, such as a mention in Slack, nil for a start in moor.
	// The task records it as a line that went in with the prompt, so a reply finds the mention and nothing types it again.
	Said *domain.MessageData
	// InThread is a start a chat thread made, whose task is that thread's one conversation.
	InThread bool
	// InBox is the held Box the person started the task in, empty for none.
	InBox domain.TaskID
}

// RepoSettingsError is a start that took the repository's access, whose settings do not read.
type RepoSettingsError struct {
	Repo domain.Repo
	Err  error
}

func (e *RepoSettingsError) Error() string {
	detail := e.Err.Error()
	var invalid *domain.InvalidSettingsError
	if errors.As(e.Err, &invalid) {
		parts := make([]string, len(invalid.Problems))
		for i, p := range invalid.Problems {
			parts[i] = fmt.Sprintf("line %d: %s", p.Line, p.Message)
		}
		detail = strings.Join(parts, "; ")
	}
	return fmt.Sprintf("%s's settings do not read (%s). Fix them on Repositories, then start again.", e.Repo.Path, detail)
}

func (e *RepoSettingsError) Unwrap() error { return e.Err }

// StartByPerson makes a waiting task. The same ID with the same inputs returns that task.
func (s *Service) StartByPerson(ctx context.Context, in StartInput) (Outcome, error) {
	in, note, err := s.startingAccess(ctx, in)
	if err != nil {
		return Outcome{}, err
	}
	t, err := personTask(in)
	if err != nil {
		return Outcome{}, err
	}
	if t.Harness, t.Experiments, err = s.harnessOf(ctx, in.Harness, in.ID); err != nil {
		return Outcome{}, err
	}
	if err := s.ownKey(ctx, t); err != nil {
		return Outcome{}, err
	}
	if err := s.admit(ctx, t.Repo); err != nil {
		return Outcome{}, err
	}
	t.SpecVersion = 1
	form := domain.OwnSpecForm{Prompt: in.Prompt, ReviewPrompt: in.ReviewPrompt, Harness: in.Harness, Forge: in.Forge}
	spec := &domain.TaskSpecWrite{File: domain.OwnSpecFile(in.ID), Text: domain.OwnSpecText(form), By: in.By}
	rows := []row{createdRow("started by " + string(in.By))}
	if note != "" {
		rows = append(rows, row{domain.KindNote, domain.NoteData{Text: note}})
	}
	if in.Said != nil {
		rows = append(rows, row{domain.KindMessage, *in.Said}, row{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, in.Said.ID)}})
	}
	return s.create(ctx, t, rows, spec)
}

// startingAccess gives in the access its repository's settings set for prompts, when it asks for that, and the note
// that says where the access came from. The settings that set none give read. Settings that cannot be read fail the
// start: there is no fallback.
func (s *Service) startingAccess(ctx context.Context, in StartInput) (StartInput, string, error) {
	if in.OwnsNoRepo {
		return s.amongAccess(ctx, in)
	}
	if !in.RepoDefault {
		return in, "", nil
	}
	grants, version, err := s.promptForge(ctx, in.Repo)
	if err != nil {
		return in, "", err
	}
	got := domain.SettingsAccess(in.Repo, grants, version)
	in.Forge = grants
	if got.Source == domain.AccessDefault {
		in.Forge = []domain.ForgeGrant{{Here: true, Actions: got.Actions}}
	}
	return in, domain.StartNote(got), nil
}

// amongAccess gives in the access each repository of Among gives prompts, on that repository alone, and lists them in its
// prompt. With none in Among it gives in no access and tells the prompt that the channel is linked to no repository.
func (s *Service) amongAccess(ctx context.Context, in StartInput) (StartInput, string, error) {
	in.Forge = nil
	access := make([]domain.StartAccess, len(in.Among))
	for i, repo := range in.Among {
		grants, version, err := s.promptForge(ctx, repo)
		if err != nil {
			return in, "", err
		}
		in.Forge = append(in.Forge, domain.AmongGrants(repo, grants)...)
		access[i] = domain.SettingsAccess(repo, grants, version)
	}
	if len(in.Among) == 0 {
		in.Prompt += "\n\n" + domain.NoChannelText(in.Known)
		return in, "", nil
	}
	in.Prompt += "\n\n" + domain.AmongText(access)
	return in, "", nil
}

// promptForge reads the access the settings of repo give prompts, and their version.
func (s *Service) promptForge(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
	if s.cfg.PromptForge == nil {
		return nil, 0, nil
	}
	grants, version, err := s.cfg.PromptForge(ctx, repo)
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		return nil, 0, &RepoSettingsError{Repo: repo, Err: err}
	case err != nil:
		return nil, 0, fmt.Errorf("read the prompt settings of %s: %w", repo.Path, err)
	}
	return grants, version, nil
}

// StartPrepare makes the waiting task that prepares a repository on one machine. It is a person's plain-prompt task that
// reads its repository, with the mark no other start gives.
func (s *Service) StartPrepare(ctx context.Context, p domain.PrepareStart) (Outcome, error) {
	in := StartInput{ID: p.ID, Repo: p.Repo, Prompt: p.Prompt, By: p.By, Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	t, err := personTask(in)
	if err != nil {
		return Outcome{}, err
	}
	if t.Harness, t.Experiments, err = s.harnessOf(ctx, "", p.ID); err != nil {
		return Outcome{}, err
	}
	t.SpecVersion, t.Commit, t.Prepare = 1, p.Commit, &p.Mark
	spec := &domain.TaskSpecWrite{File: domain.OwnSpecFile(p.ID), Text: domain.OwnSpecText(domain.OwnSpecForm{Prompt: p.Prompt, Forge: in.Forge}), By: p.By}
	return s.create(ctx, t, []row{createdRow("prepares " + p.Repo.String() + " on " + string(p.Mark.Machine))}, spec)
}

func personTask(in StartInput) (domain.Task, error) {
	if in.ID == "" || in.By == "" || !in.Repo.Complete() {
		return domain.Task{}, fmt.Errorf("%w: a task needs an id, a person and a repository", ErrBadInput)
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return domain.Task{}, fmt.Errorf("%w: no prompt", ErrBadInput)
	}
	repos, err := domain.ResolveGrants(in.Forge, in.Repo)
	if err != nil {
		return domain.Task{}, fmt.Errorf("task %s: %w", in.ID, err)
	}
	return domain.Task{
		ID: in.ID, Repo: in.Repo, Prompt: in.Prompt, ReviewPrompt: in.ReviewPrompt,
		StartedBy: in.By, Ref: in.Ref, State: domain.Queued, Harness: in.Harness, Repos: repos,
		PersonWaits: domain.StartedFrom{By: in.By}.PersonWaits(), OwnsNoRepo: in.OwnsNoRepo, InThread: in.InThread, InBox: in.InBox,
	}, nil
}

// harnessOf is the launcher a new task runs: the one named, else the settings' choice for id, with the experiment
// arms that made it.
func (s *Service) harnessOf(ctx context.Context, named string, id domain.TaskID) (string, map[string]string, error) {
	if named != "" {
		h, err := domain.ParseHarness(named)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		return h, nil, nil
	}
	if s.cfg.Harnesses == nil {
		return domain.DefaultHarness, nil, nil
	}
	pick, err := s.cfg.Harnesses(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("read the default harness: %w", err)
	}
	h, arms := pick(id)
	return h, arms, nil
}

// ownKey refuses t, before anything is made, when a person starts it by hand on an agent whose key they lack.
func (s *Service) ownKey(ctx context.Context, t domain.Task) error {
	who, ok := t.KeyHolder()
	if !ok || s.cfg.OwnKey == nil {
		return nil
	}
	return s.cfg.OwnKey(ctx, who, t.Harness)
}

// admit refuses a task on repo, before anything is made, when Admit knows its start would fail for a reason waiting
// does not mend.
func (s *Service) admit(ctx context.Context, repo domain.Repo) error {
	if s.cfg.Admit == nil {
		return nil
	}
	return s.cfg.Admit(ctx, repo)
}

// OwnKey refuses by a start by hand on harness, or for none on the default a Try's task takes, as a start would.
func (s *Service) OwnKey(ctx context.Context, by domain.Person, harness string) error {
	h, _, err := s.harnessOf(ctx, harness, "")
	if err != nil {
		return err
	}
	return s.ownKey(ctx, domain.Task{StartedBy: by, Harness: h})
}

// Retry starts a new task for by with an ended plain-prompt task's inputs and records the link on it, on the old task's harness.
// An event task has no retry: its key stays taken, so the web re-runs it as a Run of its spec. Nor has a Prepare task,
// whose state is claimed anew for each task.
func (s *Service) Retry(ctx context.Context, newID, oldID domain.TaskID, by domain.Person) (Outcome, error) {
	return s.RetryAs(ctx, newID, oldID, by, "")
}

// RetryAs is Retry on the launcher named, or the old task's when none is.
func (s *Service) RetryAs(ctx context.Context, newID, oldID domain.TaskID, by domain.Person, harness string) (Outcome, error) {
	old, err := s.store.Load(ctx, oldID)
	if err != nil {
		return Outcome{}, fmt.Errorf("load task %s: %w", oldID, err)
	}
	if old.State.Live() || old.Event != nil || old.Prepare != nil || newID == "" || by == "" {
		return Outcome{}, fmt.Errorf("task %s: %w: retry needs an ended plain-prompt task, a new id and a person", oldID, domain.ErrRefused)
	}
	arms := map[string]string(nil)
	if harness == "" {
		harness, arms = old.Harness, old.Experiments
	}
	harness, more, err := s.harnessOf(ctx, harness, newID)
	if err != nil {
		return Outcome{}, err
	}
	if more != nil {
		arms = more
	}
	t := old.Again(newID, by)
	t.Harness, t.Experiments = harness, arms
	if err := s.ownKey(ctx, t); err != nil {
		return Outcome{}, err
	}
	if err := s.admit(ctx, t.Repo); err != nil {
		return Outcome{}, err
	}
	text, err := s.retrySpec(ctx, old, harness)
	if err != nil {
		return Outcome{}, err
	}
	t.SpecVersion = 1
	rows := []row{createdRow("retry of " + string(oldID)), {domain.KindNote, domain.NoteData{Text: "retry of " + string(oldID)}}}
	var takes domain.TaskID
	if old.InThread {
		takes = oldID
	}
	return s.createIn(ctx, t, rows, &domain.TaskSpecWrite{File: domain.OwnSpecFile(newID), Text: text, By: by}, takes)
}

// retrySpec is the own spec of a retry of old on harness: the newest version of old's own spec, or for a task started
// before own specs were stored, one made from its row.
func (s *Service) retrySpec(ctx context.Context, old domain.Task, harness string) (string, error) {
	v, err := s.store.LatestTaskSpec(ctx, domain.OwnSpecFile(old.ID))
	switch {
	case err == nil && v.Text != "":
		return domain.OwnSpecWithHarness(v.Text, harness), nil
	case err == nil || errors.Is(err, domain.ErrNotFound):
		form := domain.OwnSpecForm{Prompt: old.Prompt, ReviewPrompt: old.ReviewPrompt, Harness: harness, Forge: domain.GrantsOf(old.Repos, old.Repo)}
		return domain.OwnSpecText(form), nil
	}
	return "", fmt.Errorf("read the own spec of task %s: %w", old.ID, err)
}

func createdRow(reason string) row {
	return row{domain.KindState, domain.StateData{To: domain.Queued.String(), Reason: reason}}
}

// create stores a new task, and spec as its own spec when given, unless its id, or its event key, already names one.
func (s *Service) create(ctx context.Context, t domain.Task, rows []row, spec *domain.TaskSpecWrite) (Outcome, error) {
	return s.createIn(ctx, t, rows, spec, "")
}

// createIn is create for a task that takes over the chat thread of the task takes, none when it is empty.
func (s *Service) createIn(ctx context.Context, t domain.Task, rows []row, spec *domain.TaskSpecWrite, takes domain.TaskID) (Outcome, error) {
	var out Outcome
	err := s.retry(fmt.Sprintf("start %s", t.ID), func() error {
		var err error
		out, err = s.createOnce(ctx, t, rows, spec, takes)
		return err
	}, domain.ErrExists)
	return out, err
}

func (s *Service) createOnce(ctx context.Context, t domain.Task, rows []row, spec *domain.TaskSpecWrite, takes domain.TaskID) (Outcome, error) {
	existing, found, err := s.find(ctx, t)
	if err != nil || found {
		return Outcome{Task: existing}, err
	}
	e := s.env()
	t.CreatedAt = e.now
	if spec != nil {
		spec.At = e.now
	}
	return s.commit(ctx, e, decision{task: t, rows: rows, spec: spec, takes: takes}, true)
}

func (s *Service) find(ctx context.Context, t domain.Task) (domain.Task, bool, error) {
	if key, ok := t.Key(); ok {
		got, err := s.store.ByKey(ctx, key)
		if err == nil {
			return got, true, nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return domain.Task{}, false, fmt.Errorf("find task by key: %w", err)
		}
	}
	got, err := s.store.Load(ctx, t.ID)
	if err == nil {
		if differs := inputDiffs(got, t); len(differs) > 0 {
			return domain.Task{}, false, &IDTakenError{ID: t.ID, Differs: differs}
		}
		return got, true, nil
	}
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Task{}, false, nil
	}
	return domain.Task{}, false, fmt.Errorf("load task %s: %w", t.ID, err)
}
