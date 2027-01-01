package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/taskspec"
)

// TaskSpec is the newest version of the task's spec, for its agent to propose a change over.
func (a asks) TaskSpec(ctx context.Context, id domain.TaskID, token string) (domain.StoredSpec, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.StoredSpec{}, domain.ErrBadToken
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return domain.StoredSpec{}, fmt.Errorf("the task spec of %s: %w", id, err)
	}
	return a.taskSpecOf(ctx, t)
}

// taskSpecOf is the newest version of the saved spec t started from, or of its own. A task from before own specs were
// stored has none: its own spec is then made from its row, as version 0.
func (a asks) taskSpecOf(ctx context.Context, t domain.Task) (domain.StoredSpec, error) {
	file := domain.OwnSpecFile(t.ID)
	if t.Spec != nil {
		file = t.Spec.File
	}
	cur, err := a.taskSpecs.Current(ctx, file)
	if err != nil {
		return domain.StoredSpec{}, err //nolint:wrapcheck // the service names the spec
	}
	if t.Spec == nil && cur.N == 0 {
		cur.Text = domain.OwnSpecText(domain.OwnSpecForm{Prompt: t.Prompt, ReviewPrompt: t.ReviewPrompt, Harness: t.Harness, Forge: domain.GrantsOf(t.Repos, t.Repo)})
	}
	return domain.StoredSpec{File: file, SettingsVersion: cur}, nil
}

// appliedOrNobody is done when the change applied with no person, or when it would open an ask nobody who decides is told of.
func (a asks) appliedOrNobody(ctx context.Context, t domain.Task, cur domain.StoredSpec, in domain.Ask, nobody func() (bool, error)) (domain.Ask, bool, error) {
	if got, done, err := a.ownNoMore(ctx, t, cur, in); done {
		return got, true, err
	}
	none, err := nobody()
	if err == nil && none {
		err = domain.ErrNobodyDecides
	}
	return domain.Ask{}, err != nil, err
}

// ProposeTaskSpec keeps the task's proposed spec as an ask, once it passes a save's checks.
func (a asks) ProposeTaskSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask, nobody func() (bool, error)) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	cur, err := a.taskSpecBase(ctx, t)
	if err != nil {
		return domain.Ask{}, err
	}
	if got, done, err := a.appliedOrNobody(ctx, t, cur, in, nobody); done {
		return got, err
	}
	// An older build reads this ask as a proposal whose page is the task's own, and applies nothing.
	in.Change = "/tasks/" + string(id)
	return a.proposeOver(ctx, t, max(cur.N, 1), in, func() (*domain.SpecChange, error) {
		if err := a.takesProposalOf(ctx, t, cur); err != nil {
			return nil, err
		}
		checked := func(ctx context.Context, _ domain.SettingsVersion, in domain.Ask) (string, error) {
			return a.checkedText(ctx, cur, in)
		}
		c, err := checkedChange(ctx, cur.File, cur.SettingsVersion, in, checked)
		if err != nil || t.Measured() || cur.N != 0 {
			return c, err
		}
		first, err := a.firstOwnSpec(ctx, t, cur)
		if err != nil {
			return nil, err
		}
		c.Base = first.N
		return c, nil
	})
}

// ownNoMore applies at once, as saved by the agent, a proposal of t's own spec cur that gives no more access, through the
// apply a person's Apply takes. It is not done, having changed nothing, for any other proposal.
func (a asks) ownNoMore(ctx context.Context, t domain.Task, cur domain.StoredSpec, in domain.Ask) (domain.Ask, bool, error) {
	if t.Spec != nil || t.Measured() || !t.State.Live() || t.WaitsForStarted() || in.Spec == nil {
		return domain.Ask{}, false, nil
	}
	if err := a.takesProposalOf(ctx, t, cur); err != nil {
		return domain.Ask{}, true, err
	}
	c, err := checkedChange(ctx, cur.File, cur.SettingsVersion, in, func(ctx context.Context, _ domain.SettingsVersion, in domain.Ask) (string, error) {
		return a.checkedText(ctx, cur, in)
	})
	if err != nil {
		return domain.Ask{}, true, err
	}
	was, errWas := a.taskSpecs.Own(cur.Text)
	now, errNow := a.taskSpecs.Own(c.Text)
	if errWas != nil || errNow != nil || t.OwnSpecMore(was, now) {
		return domain.Ask{}, false, nil
	}
	if cur.N == 0 {
		first, err := a.firstOwnSpec(ctx, t, cur)
		if err != nil {
			return domain.Ask{}, true, err
		}
		c.Base = first.N
	}
	ask := domain.Ask{Task: t.ID, Kind: domain.AskPropose, Spec: c, Text: fmt.Sprintf("Changed by the agent of task %s, with no more access: %s", t.ID, domain.FirstLine(in.Text))}
	tell, err := a.saveApplied(context.WithoutCancel(ctx), t, ask, domain.BoxAgent, domain.Sight{})
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
		return domain.Ask{}, true, fmt.Errorf("%w: %s moved on to v%d first, so nothing changed: propose again", domain.ErrRefused, domain.DocNounOf(c.File), stale.Newest)
	case err != nil:
		return domain.Ask{}, true, err
	}
	tell(context.WithoutCancel(ctx))
	ask.Answered, ask.Answer = true, domain.ApplyAnswer
	return ask, true, nil
}

// ProposeSettings keeps the task's proposed organisation settings as an ask over their newest version, once the text
// passes the checks of a save and holds no hidden character on an added line. Its key holds that version. A task a Try
// measures keeps the proposal apart, over the version the task started under.
func (a asks) ProposeSettings(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	cur, err := a.settingsBase(ctx, t)
	if err != nil {
		return domain.Ask{}, err
	}
	return a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		return checkedChange(ctx, domain.SettingsDoc, cur, in, a.checkedSettings)
	})
}

// expiring is the proposal in with the time it lapses, unless t's starter answers it.
func (a asks) expiring(t domain.Task, in domain.Ask) domain.Ask {
	if !t.StarterAnswers(in.Kind) && a.expiry > 0 {
		in.Expires = time.Now().Add(a.expiry)
	}
	return in
}

// settingsBase is the version of the organisation settings a proposal of t is over: the one a task a Try measures
// started under, else the newest.
func (a asks) settingsBase(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	if t.Measured() {
		return a.armSettings(ctx, t)
	}
	return a.newestSettings(ctx)
}

// takesProposal refuses a task that ended, or that started from the home's spec, a proposal of its spec cur.
func (a asks) takesProposal(ctx context.Context, t domain.Task, cur domain.StoredSpec) error {
	if err := a.keepsOpen(ctx, t, cur.File); err != nil {
		return err
	}
	if t.Spec != nil && t.SpecVersion == 0 {
		return fmt.Errorf("%w: this task started from %s in the organisation's home, not from a version kept in moor, so it takes no proposal", domain.ErrRefused, cur.File)
	}
	return nil
}

// keepsOpen refuses a task that ended a proposal of its spec, the document file names.
func (a asks) keepsOpen(ctx context.Context, t domain.Task, file string) error {
	kept, err := keepsSession(ctx, a.db, t)
	if err != nil {
		return err
	}
	if !kept {
		return fmt.Errorf("%w: this task is %s, so it proposes no change to %s", domain.ErrRefused, t.State, domain.DocNounOf(file))
	}
	return nil
}

// checkedText is the text a proposal over cur gives once it passes the checks of a save.
func (a asks) checkedText(ctx context.Context, cur domain.StoredSpec, in domain.Ask) (string, error) {
	text, err := proposedText(cur.Text, in, yamlfile.ApplyEdits)
	if err != nil {
		return "", err
	}
	var invalid *domain.InvalidSettingsError
	switch err := a.taskSpecs.CheckSaved(ctx, cur.File, text); {
	case errors.As(err, &invalid):
		return "", fmt.Errorf("%w: the proposed text has problems: %s", domain.ErrRefused, problemsLine(invalid.Problems))
	case err != nil:
		return "", err //nolint:wrapcheck // the service names the spec
	case text == cur.Text:
		return "", fmt.Errorf("%w: the proposed text is the same as v%d", domain.ErrRefused, max(cur.N, 1))
	}
	return text, nil
}

// checkedRepoSpec is the text a proposal over cur gives once it passes the checks of a save.
func (a asks) checkedRepoSpec(ctx context.Context, cur domain.SettingsVersion, in domain.Ask) (string, error) {
	text, err := proposedText(cur.Text, in, yamlfile.EditRepoSpec)
	if err != nil {
		return "", err
	}
	problems, err := a.repoSpecs.Check(ctx, text)
	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // the service names the spec
	case len(problems) > 0:
		return "", fmt.Errorf("%w: the proposed text has problems: %s", domain.ErrRefused, problemsLine(problems))
	case text == cur.Text:
		return "", fmt.Errorf("%w: the proposed text is the same as v%d", domain.ErrRefused, cur.N)
	}
	return text, nil
}

// proposedText is the whole text a proposal of a spec whose newest text is cur gives: its Spec.Text, or cur with its
// SpecEdits applied by apply, and cur itself with the error for edits that do not apply.
func proposedText(cur string, in domain.Ask, apply func([]byte, []domain.SpecEdit) ([]byte, error)) (string, error) {
	if len(in.SpecEdits) == 0 {
		return in.Spec.Text, nil
	}
	out, err := apply([]byte(cur), in.SpecEdits)
	if err != nil {
		return cur, fmt.Errorf("%w: the edits do not apply: %w", domain.ErrRefused, err)
	}
	return string(out), nil
}

// checkedChange is the change of the document file over its version cur that the ask in proposes, once the text passes the
// document's own checks and no line it adds holds a character that does not show.
func checkedChange(ctx context.Context, file string, cur domain.SettingsVersion, in domain.Ask, checked func(context.Context, domain.SettingsVersion, domain.Ask) (string, error)) (*domain.SpecChange, error) {
	text, err := checked(ctx, cur, in)
	if err != nil {
		return nil, err
	}
	if err := hiddenRefusal(cur.Text, text); err != nil {
		return nil, err
	}
	return &domain.SpecChange{File: file, Base: cur.N, Text: text}, nil
}

// hiddenRefusal refuses text, a change of was, when a line it adds holds a character that does not show in a diff.
func hiddenRefusal(was, text string) error {
	if line := domain.HiddenAddedLine(settings.Diff(was, text)); line > 0 {
		return fmt.Errorf("%w: a line the proposal adds holds a character that does not show, on line %d", domain.ErrRefused, line)
	}
	return nil
}

// firstOwnSpec stores cur, a task's own spec made from its row, as its version 1, or reads the one another call stored.
func (a asks) firstOwnSpec(ctx context.Context, t domain.Task, cur domain.StoredSpec) (domain.StoredSpec, error) {
	save := domain.TaskSpecSave{File: cur.File, SettingsSave: domain.SettingsSave{Text: cur.Text, Note: "made from the task, which started before its spec was stored", By: t.StartedBy}}
	saved, err := a.taskSpecs.Save(ctx, save)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
		return a.taskSpecOf(ctx, t)
	case err != nil:
		return domain.StoredSpec{}, err //nolint:wrapcheck // the service names the spec
	}
	return domain.StoredSpec{File: cur.File, SettingsVersion: saved.Version}, nil
}

// applyTaskSpec saves a task spec proposal as the version after its base. While the task lives, the same write moves it
// to that version of the spec it runs from, its own or a saved one: its forge grants become the new text's, and its
// proxies read the new permissions.hosts at their next policy read. An ended task's Apply only saves a saved spec.
func (a asks) applyTaskSpec(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) (afterSave, error) {
	c := ask.Spec
	note := strings.TrimSpace(ask.Text)
	if !t.State.Live() && !ask.Kind.AfterEnd() {
		return tellNothing, fmt.Errorf("ask %d of %s: %w: task %s is %s, so its stored prompt takes no change from this proposal", ask.ID, ask.Task, domain.ErrRefused, t.ID, t.State)
	}
	if !t.State.Live() && c.Kind() != domain.TaskSpecKind {
		return a.applySavedSpec(ctx, t, ask, by, sight)
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return tellNothing, fmt.Errorf("%w: the proposed text no longer reads: %w", domain.ErrRefused, err)
	}
	_, err = a.tasks.ApplySpec(ctx, ask.Task, domain.TaskSpecWrite{File: c.File, Base: c.Base, Text: c.Text, Note: note, By: by}, spec.Forge, sight)
	if err == nil {
		return a.heldOut(c.File, domain.SettingsVersion{N: c.Base + 1, Text: c.Text, Note: note, SavedBy: by}, ask, by, sight), nil
	}
	if !errors.Is(err, domain.ErrStaleSettings) {
		return tellNothing, err //nolint:wrapcheck // the service names the task
	}
	cur, curErr := a.taskSpecs.Current(ctx, c.File)
	if curErr != nil {
		return tellNothing, errors.Join(err, curErr)
	}
	return tellNothing, &domain.StaleSettingsError{Newest: cur.N}
}

// heldOut tells of version v of file, which an Apply of ask saved, once its answer is recorded, unless ask reverts.
func (a asks) heldOut(file string, v domain.SettingsVersion, ask domain.Ask, by domain.Person, sight domain.Sight) afterSave {
	if ask.Kind.Reverts() || a.specSaved == nil {
		return tellNothing
	}
	return func(ctx context.Context) { a.specSaved(ctx, file, v, by, sight) }
}

// applySavedSpec saves the change ask proposes of the saved spec t, an ended task, started from as the version after its
// base, and tells of it once answered unless the ask reverts.
func (a asks) applySavedSpec(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) (afterSave, error) {
	if err := savedGrantRefusal(a.taskSpecs, t, ask.Spec.Text, sight); err != nil {
		return tellNothing, err
	}
	return a.saveProposedSpec(ctx, ask, by, sight)
}

func (a asks) saveProposedSpec(ctx context.Context, ask domain.Ask, by domain.Person, sight domain.Sight) (afterSave, error) {
	c := ask.Spec
	saved, err := a.taskSpecs.Save(ctx, domain.TaskSpecSave{File: c.File, SettingsSave: domain.SettingsSave{Base: c.Base, Text: c.Text, Note: strings.TrimSpace(ask.Text), By: by}})
	if err != nil || saved.Unchanged {
		return tellNothing, err //nolint:wrapcheck // the service names the spec
	}
	return a.heldOut(c.File, saved.Version, ask, by, sight), nil
}

// savedGrantRefusal refuses text, a change of the saved spec t started from, that grants more than t holds on a
// repository the person who sees with sight could not start a task on, as an Apply of a task's own spec does.
func savedGrantRefusal(specs *taskspec.Service, t domain.Task, text string, sight domain.Sight) error {
	spec, err := specs.Check(text)
	if err != nil {
		return fmt.Errorf("%w: the proposed text no longer reads: %w", domain.ErrRefused, err)
	}
	_, changes, err := t.AccessChange(spec.Forge)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if why := domain.GrantRefusal(changes, sight); why != "" {
		return fmt.Errorf("%w: %s", domain.ErrRefused, why)
	}
	return nil
}

// treesGained is each repository of next that t gets a tree of once it holds the grants next, by the rule a start and
// forge_clone give trees by, and not here already: the start record holds a commit of it, or for a task with no start
// record yet, its start brings it. Those are the ones forge_clone checks out.
func (a asks) treesGained(ctx context.Context, t domain.Task, next []domain.TaskRepo) ([]domain.Repo, error) {
	if len(next) == 0 || a.trees == nil {
		return nil, nil
	}
	here := func(repo domain.Repo) bool { return t.Lock.CommitOf(repo) != "" }
	if t.Lock == nil {
		before, err := a.trees(ctx, t)
		if err != nil {
			return nil, err
		}
		here = func(repo domain.Repo) bool { return before(repo.String()) }
	}
	granted := t
	granted.Repos = next
	after, err := a.trees(ctx, granted)
	if err != nil {
		return nil, err
	}
	var out []domain.Repo
	for _, r := range next {
		if after(r.Repo.String()) && !here(r.Repo) {
			out = append(out, r.Repo)
		}
	}
	return out, nil
}

// blockedRequests are the settings service's blocked requests, whose Allow, This saved task writes through asks and
// Allow, This Box through boxSpecs.
type blockedRequests struct {
	*settings.Service
	asks
	boxSpecs
}

// AllowTaskSpec writes the requests' lines into their tasks' saved task as one version and settles them in every task
// of it, whose rows carry the line to runs already started. Only a person signed in as themselves writes it.
func (a asks) AllowTaskSpec(ctx context.Context, ids []domain.BlockedID, by domain.Person) (domain.TaskSpecAllow, error) {
	rows, t, err := a.specAllowable(ctx, ids, by)
	if err != nil {
		return domain.TaskSpecAllow{}, err
	}
	cur, err := a.taskSpecOf(ctx, t)
	if err != nil {
		return domain.TaskSpecAllow{}, err
	}
	text := []byte(cur.Text)
	for _, b := range rows {
		line, _ := b.BoxLine()
		if text, err = yamlfile.AllowBoxHost(text, line); err != nil {
			return domain.TaskSpecAllow{}, fmt.Errorf("allow %s in %s: %w", b.Request(), cur.File, asProblems(err))
		}
	}
	save := domain.TaskSpecSave{File: cur.File, SettingsSave: domain.SettingsSave{Base: cur.N, Text: string(text), Note: "Allow, This task spec on blocked request " + domain.BlockedNote(rows), By: by}}
	if _, err := a.taskSpecs.Save(ctx, save); err != nil {
		return domain.TaskSpecAllow{}, err //nolint:wrapcheck // the service names the spec
	}
	scope := domain.BlockedScopeOf(rows)
	scope.File = t.Spec.File
	if _, err := a.db.SettleBlocked(ctx, scope, domain.AllowedTaskSpec, string(by), time.Now()); err != nil {
		return domain.TaskSpecAllow{}, fmt.Errorf("decide blocked requests %v: %w", ids, err)
	}
	line, _ := rows[0].BoxLine()
	return domain.TaskSpecAllow{File: cur.File, Line: line, Version: cur.N + 1}, nil
}

// specAllowable is the rows of ids, newest first, and the first live task of them, whose saved task takes their lines.
func (a asks) specAllowable(ctx context.Context, ids []domain.BlockedID, by domain.Person) ([]domain.BlockedRequest, domain.Task, error) {
	rows, tasks, err := a.blockedRows(ctx, ids)
	if err != nil {
		return nil, domain.Task{}, err
	}
	i := max(slices.IndexFunc(tasks, func(t domain.Task) bool { return t.State.Live() }), 0)
	t := tasks[i]
	switch {
	case !by.Decides():
		return rows, t, fmt.Errorf("%w: a person adds the line to %s from here, not the task's agent, its terminal or a service token: sign in as yourself", domain.ErrRefused, domain.DocNounOf(domain.SpecFileOf(t)))
	case t.Spec == nil:
		return rows, t, fmt.Errorf("%w: task %s runs no saved task; allow it for its Box", domain.ErrRefused, t.ID)
	case !t.State.Live():
		return rows, t, fmt.Errorf("%w: task %s is %s", domain.ErrRefused, t.ID, t.State)
	case t.SpecVersion == 0:
		return rows, t, fmt.Errorf("%w: task %s started from %s in the organisation's home, not from a version kept in moor", domain.ErrRefused, t.ID, t.Spec.File)
	}
	slices.SortStableFunc(rows, func(x, y domain.BlockedRequest) int { return y.LastAt.Compare(x.LastAt) })
	return rows, t, nil
}

func (a asks) blockedRows(ctx context.Context, ids []domain.BlockedID) ([]domain.BlockedRequest, []domain.Task, error) {
	var rows []domain.BlockedRequest
	var tasks []domain.Task
	for _, id := range ids {
		b, err := a.db.BlockedRequest(ctx, id)
		if err != nil {
			return nil, nil, fmt.Errorf("blocked request %d: %w", id, err)
		}
		t, err := a.db.Load(ctx, b.Task)
		if err != nil {
			return nil, nil, fmt.Errorf("task %s: %w", b.Task, err)
		}
		rows, tasks = append(rows, b), append(tasks, t)
		if !b.AllowsForBox() || t.SpecRef() != tasks[0].SpecRef() {
			return nil, nil, fmt.Errorf("%w: %s cannot be allowed in the saved task of task %s", domain.ErrRefused, b.Request(), tasks[0].ID)
		}
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("allow in a saved task: no request: %w", domain.ErrNotFound)
	}
	return rows, tasks, nil
}
