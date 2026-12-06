package main

import (
	"context"
	"errors"
	"fmt"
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

// ProposeTaskSpec keeps the task's proposed spec as an ask over its newest version, once it passes a save's checks.
func (a asks) ProposeTaskSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	known, t, err := a.opening(ctx, id, token, in.Key)
	if err != nil || known != nil {
		return deref(known), err
	}
	cur, err := a.taskSpecOf(ctx, t)
	if err != nil {
		return domain.Ask{}, err
	}
	text := in.Spec.Text
	var invalid *domain.InvalidSettingsError
	switch err := a.taskSpecs.CheckFile(cur.File, text); {
	case !t.State.Live():
		return domain.Ask{}, fmt.Errorf("%w: this task is %s, so it proposes no change to its spec", domain.ErrRefused, t.State)
	case t.Spec != nil && t.SpecVersion == 0:
		return domain.Ask{}, fmt.Errorf("%w: this task started from %s in the team's home, not from a version kept in moor, so it takes no proposal", domain.ErrRefused, cur.File)
	case errors.As(err, &invalid):
		return domain.Ask{}, fmt.Errorf("%w: the proposed task spec has problems: %s", domain.ErrRefused, problemsLine(invalid.Problems))
	case err != nil:
		return domain.Ask{}, err //nolint:wrapcheck // the service names the spec
	case text == cur.Text:
		return domain.Ask{}, fmt.Errorf("%w: the proposed task spec is the same as v%d", domain.ErrRefused, max(cur.N, 1))
	}
	if cur.N == 0 {
		if cur, err = a.firstOwnSpec(ctx, t, cur); err != nil {
			return domain.Ask{}, err
		}
	}
	in.Task = id
	in.Spec = &domain.SpecChange{File: cur.File, Base: cur.N, Text: text}
	// An older build reads this ask as a proposal whose page is the task's own, and applies nothing.
	in.Change = "/tasks/" + string(id)
	if t.StartedBy.Kind() == domain.PersonEvent && a.expiry > 0 {
		in.Expires = time.Now().Add(a.expiry)
	}
	return a.raise(ctx, in)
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

// applyTaskSpec saves a task spec proposal as the version after its base. On the task's own spec the same write moves
// the task's forge grants to the new text's, which its proxies read at their next policy read.
func (a asks) applyTaskSpec(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) error {
	c := ask.Spec
	note := strings.TrimSpace(ask.Text)
	if !t.State.Live() && !ask.Kind.AfterEnd() {
		return fmt.Errorf("ask %d of %s: %w: task %s is %s, so its spec takes no change from this proposal", ask.ID, ask.Task, domain.ErrRefused, t.ID, t.State)
	}
	if !strings.HasPrefix(c.File, domain.OwnSpecDir) {
		return a.applySavedSpec(ctx, t, ask, by, sight)
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return fmt.Errorf("%w: the proposed task spec no longer reads: %w", domain.ErrRefused, err)
	}
	_, err = a.tasks.ApplyOwnSpec(ctx, ask.Task, domain.TaskSpecWrite{File: c.File, Base: c.Base, Text: c.Text, Note: note, By: by}, spec.Forge, sight)
	if !errors.Is(err, domain.ErrStaleSettings) {
		return err //nolint:wrapcheck // the service names the task
	}
	cur, curErr := a.taskSpecs.Current(ctx, c.File)
	if curErr != nil {
		return errors.Join(err, curErr)
	}
	return &domain.StaleSettingsError{Newest: cur.N}
}

// applySavedSpec saves the change ask proposes of the saved spec t started from as the version after its base, and
// tells of it unless the ask reverts.
func (a asks) applySavedSpec(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) error {
	c := ask.Spec
	if err := savedGrantRefusal(a.taskSpecs, t, c.Text, sight); err != nil {
		return err
	}
	saved, err := a.taskSpecs.Save(ctx, domain.TaskSpecSave{File: c.File, SettingsSave: domain.SettingsSave{Base: c.Base, Text: c.Text, Note: strings.TrimSpace(ask.Text), By: by}})
	if err == nil && !saved.Unchanged && !ask.Kind.Reverts() && a.specSaved != nil {
		a.specSaved(ctx, c.File, saved.Version, by, sight)
	}
	return err //nolint:wrapcheck // the service names the spec
}

// savedGrantRefusal refuses text, a change of the saved spec t started from, that grants more than t holds on a
// repository the person who sees with sight could not start a task on, as an Apply of a task's own spec does.
func savedGrantRefusal(specs *taskspec.Service, t domain.Task, text string, sight domain.Sight) error {
	spec, err := specs.Check(text)
	if err != nil {
		return fmt.Errorf("%w: the proposed task spec no longer reads: %w", domain.ErrRefused, err)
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

// accessOf is how applying c moves t's access, as the proposal's card says it, and the grants t holds after it: nothing
// for a saved spec, whose Apply leaves this run's access as it is.
func (a asks) accessOf(ctx context.Context, t domain.Task, c domain.SpecChange) ([]string, []domain.TaskRepo) {
	if !strings.HasPrefix(c.File, domain.OwnSpecDir) {
		return nil, nil
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return nil, nil
	}
	next, changes, err := t.AccessChange(spec.Forge)
	if err != nil {
		return nil, nil
	}
	hosts, err := a.taskSpecs.HostLines(ctx, c.File, c.Base, c.Text)
	if err != nil {
		return nil, nil
	}
	return domain.AccessLines(changes, hosts), next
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

// blockedRequests are the settings service's blocked requests, whose Allow, This task spec writes through asks.
type blockedRequests struct {
	*settings.Service
	asks
}

// AllowTaskSpec writes the blocked request's line into the permissions.hosts of the spec its task runs from, as a new
// version noting the request, and marks the row allowed for the task spec. On the task's own spec the same write moves
// the task to that version. A saved spec's version is for the tasks that start later, and the row carries the line to
// this run. Only a person signed in as themselves writes it, as only one applies a proposal.
func (a asks) AllowTaskSpec(ctx context.Context, id domain.TaskID, bid domain.BlockedID, by domain.Person) (domain.TaskSpecAllow, error) {
	b, t, err := a.specAllowable(ctx, id, bid, by)
	if err != nil {
		return domain.TaskSpecAllow{}, err
	}
	line, _ := b.TaskSpecLine()
	cur, err := a.taskSpecOf(ctx, t)
	if err == nil && cur.N == 0 {
		cur, err = a.firstOwnSpec(ctx, t, cur)
	}
	if err != nil {
		return domain.TaskSpecAllow{}, err
	}
	text, err := yamlfile.AllowTaskHost([]byte(cur.Text), line)
	if err != nil {
		return domain.TaskSpecAllow{}, fmt.Errorf("allow %s in %s: %w", b.Request(), cur.File, asProblems(err))
	}
	w := domain.TaskSpecWrite{File: cur.File, Base: cur.N, Text: string(text), Note: fmt.Sprintf("Allow, This task spec on blocked request %s of task #%s", b.Request(), id), By: by}
	if err := a.writeAllowed(ctx, t, w); err != nil {
		return domain.TaskSpecAllow{}, err
	}
	if err := a.db.DecideBlocked(ctx, bid, domain.AllowedTaskSpec, string(by), time.Now()); err != nil {
		return domain.TaskSpecAllow{}, fmt.Errorf("decide blocked request %d: %w", bid, err)
	}
	return domain.TaskSpecAllow{File: cur.File, Line: line, Version: cur.N + 1}, nil
}

// specAllowable is the blocked row bid of task id and the task, when by may allow it in the task's spec.
func (a asks) specAllowable(ctx context.Context, id domain.TaskID, bid domain.BlockedID, by domain.Person) (domain.BlockedRequest, domain.Task, error) {
	b, err := a.db.BlockedRequest(ctx, bid)
	if err == nil && b.Task != id {
		err = domain.ErrNotFound
	}
	if err != nil {
		return b, domain.Task{}, fmt.Errorf("blocked request %d of task %s: %w", bid, id, err)
	}
	t, err := a.db.Load(ctx, id)
	switch {
	case err != nil:
		return b, t, fmt.Errorf("task %s: %w", id, err)
	case !by.Decides():
		return b, t, fmt.Errorf("%w: a person writes a task spec from here, not the task's agent, its terminal or a service token: sign in as yourself", domain.ErrRefused)
	case !b.AllowsForTaskSpec():
		return b, t, fmt.Errorf("%w: %s cannot be allowed in a task spec", domain.ErrRefused, b.Request())
	case !t.State.Live():
		return b, t, fmt.Errorf("%w: task %s is %s", domain.ErrRefused, id, t.State)
	case t.Spec != nil && t.SpecVersion == 0:
		return b, t, fmt.Errorf("%w: task %s started from %s in the team's home, not from a version kept in moor", domain.ErrRefused, id, t.Spec.File)
	}
	return b, t, nil
}

// writeAllowed saves w as the version after its base: on the task's own spec through the task, which moves to it.
func (a asks) writeAllowed(ctx context.Context, t domain.Task, w domain.TaskSpecWrite) error {
	if !strings.HasPrefix(w.File, domain.OwnSpecDir) {
		_, err := a.taskSpecs.Save(ctx, domain.TaskSpecSave{File: w.File, SettingsSave: domain.SettingsSave{Base: w.Base, Text: w.Text, Note: w.Note, By: w.By}})
		return err //nolint:wrapcheck // the service names the spec
	}
	spec, err := a.taskSpecs.Own(w.Text)
	if err != nil {
		return fmt.Errorf("%w: the spec with the line does not read: %w", domain.ErrRefused, err)
	}
	_, err = a.tasks.ApplyOwnSpec(ctx, t.ID, w, spec.Forge, domain.Sight{})
	return err //nolint:wrapcheck // the service names the task
}
