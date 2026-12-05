package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

// asks keeps the questions a task's agent puts to a person, and moves the task to waiting and back.
type asks struct {
	tokens tokens
	db     *store.Store
	tasks  *task.Service
	home   proposer
	// repoSpecs keeps the repository specs a person applies a proposal to; expiry ends a proposal of a task an event
	// started unanswered.
	repoSpecs *repospec.Service
	expiry    time.Duration
	taskSpecs *taskspec.Service
}

func newAsks(cfg config, db *store.Store, tasks *task.Service, specs homeSource, hub *githubApp, repoSpecs *repospec.Service) asks {
	return asks{newTokens(cfg.secretKey), db, tasks, homeProposer(specs, hub), repoSpecs, cfg.askExpiry, taskspec.New(db, taskSpecParser{}, systemClock{})}
}

func (a asks) Ask(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.Ask{}, domain.ErrBadToken
	}
	in.Task = id
	_, known, err := a.prior(ctx, id, in.Key, domain.AskQuestion)
	if err != nil {
		return domain.Ask{}, err
	}
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("ask for %s: %w", id, err)
	}
	if !known {
		if err := a.record(ctx, id, got, domain.AskCreated); err != nil {
			return got, err
		}
	}
	if got.Answered {
		return got, nil
	}
	if _, err := a.tasks.Asked(ctx, id); err != nil {
		return got, fmt.Errorf("ask for %s: %w", id, err)
	}
	return got, nil
}

// Deliver keeps how typing the answer of an ask of the ask tool went.
func (a asks) Deliver(ctx context.Context, id domain.TaskID, ask int64, d domain.AnswerDelivery, why string) (domain.Ask, error) {
	got, err := a.db.DeliverAsk(ctx, id, ask, d, why)
	if err != nil {
		return got, fmt.Errorf("deliver: %w", err)
	}
	return got, nil
}

func (a asks) Claim(ctx context.Context, id domain.TaskID, ask int64) (domain.Ask, error) {
	return a.db.ClaimAsk(ctx, id, ask) //nolint:wrapcheck // the store names the ask
}

func (a asks) List(ctx context.Context, id domain.TaskID) ([]domain.Ask, error) {
	return a.db.Asks(ctx, id) //nolint:wrapcheck // the store names the task
}

// Supersede closes the open asks of the task's dead session, and puts the task back to running when it waited on one.
func (a asks) Supersede(ctx context.Context, id domain.TaskID, token string) error {
	if !a.tokens.VerifyTask(id, token) {
		return domain.ErrBadToken
	}
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return err //nolint:wrapcheck // the store names the task
	}
	n, err := a.db.SupersedeAsks(ctx, id)
	if err != nil || n == 0 {
		return err //nolint:wrapcheck // the store names the task
	}
	if err := a.recordSuperseded(ctx, id, list); err != nil {
		return err
	}
	if _, err := a.tasks.AsksSuperseded(ctx, id); err != nil {
		return fmt.Errorf("supersede the asks of %s: %w", id, err)
	}
	return nil
}

// Answer is AnswerSeen for a line typed into the task's terminal, which no person's sight stands behind; it decides no
// proposal, as only a signed-in person does.
func (a asks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person) (domain.Ask, error) {
	return a.AnswerSeen(ctx, id, ask, answer, by, domain.SightOf(domain.Reach{}, "", time.Now()))
}

// AnswerSeen moves the task first, so an answer to a task that no longer waits is refused and not kept. An ask that is
// not open is refused before that, so its answer cannot move a task that waits on a newer ask, or on another open one.
// An Apply grants only what sight, the sight of the person applying, could start a task on.
func (a asks) AnswerSeen(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the store names the task
	}
	if got, done, err := a.decideKind(ctx, id, list, ask, answer, by, sight); done {
		return got, err
	}
	others := openBesides(list, ask)
	if _, err := a.tasks.Answered(ctx, id, by, others); err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	got, err := a.db.AnswerAsk(ctx, id, ask, answer, by)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the ask
	}
	if err := a.record(ctx, id, got, domain.AskAnswered); err != nil || others == 0 {
		return got, err
	}
	return got, a.lastAnswered(ctx, id, ask, by)
}

// decideKind settles an ask of a kind that the generic answer does not: it reports done with the ask and the error,
// or not done when the ask is a question, or none.
func (a asks) decideKind(ctx context.Context, id domain.TaskID, list []domain.Ask, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, bool, error) {
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == ask })
	if i < 0 {
		return domain.Ask{}, false, nil
	}
	x := list[i]
	switch {
	case x.Superseded:
		return x, true, fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", ask, id, domain.ErrRefused)
	case x.Kind != domain.AskQuestion && !by.Decides():
		return x, true, fmt.Errorf("ask %d of %s: %w: %s", ask, id, domain.ErrRefused, decidedByPerson)
	case x.Spec != nil:
		got, err := a.decideSpec(ctx, x, answer, by, sight)
		return got, true, err
	case x.Revert():
		got, err := a.settle(ctx, x, answer, by)
		return got, true, err
	case x.Kind == domain.AskPropose:
		return x, true, fmt.Errorf("ask %d of %s: %w: a proposed change is merged or dropped on its page, %s", ask, id, domain.ErrRefused, x.Change)
	}
	return domain.Ask{}, false, nil
}

// lastAnswered moves the task to running when ask, answered, was the last open one after all.
func (a asks) lastAnswered(ctx context.Context, id domain.TaskID, ask int64, by domain.Person) error {
	list, err := a.db.Asks(ctx, id)
	if err != nil || openBesides(list, ask) > 0 {
		return err //nolint:wrapcheck // the store names the task
	}
	if _, err := a.tasks.Answered(ctx, id, by, 0); err != nil {
		return fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	return nil
}

func openBesides(list []domain.Ask, ask int64) int {
	n := 0
	for _, x := range list {
		if x.ID != ask && x.Open() {
			n++
		}
	}
	return n
}

// recordSuperseded records the asks of list that the supersede just closed, the open ones but for a proposal.
func (a asks) recordSuperseded(ctx context.Context, id domain.TaskID, list []domain.Ask) error {
	for _, x := range list {
		if !x.Answered && !x.Superseded && x.Kind != domain.AskPropose {
			if err := a.record(ctx, id, x, domain.AskSuperseded); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a asks) record(ctx context.Context, id domain.TaskID, ask domain.Ask, ev domain.AskEvent) error {
	if _, err := a.tasks.RecordAsk(ctx, id, domain.AskDataOf(ask, ev)); err != nil {
		return fmt.Errorf("record ask %d of %s: %w", ask.ID, id, err)
	}
	return nil
}

// decidedByPerson is why only a person's own request decides a proposal.
const decidedByPerson = "a person decides a proposal, not the task's agent, its terminal or a service token: sign in as yourself to decide it"

// sameKind refuses a call whose key holds an ask of another kind: a question never answers a proposal, and a
// proposal never takes the key of a question.
func sameKind(prior domain.Ask, kind domain.AskKind) error {
	if prior.Kind == kind {
		return nil
	}
	if prior.Kind == domain.AskQuestion {
		return fmt.Errorf("%w: key %s holds a question, not a proposal: propose under a new key", domain.ErrRefused, prior.Key)
	}
	return fmt.Errorf("%w: key %s holds a proposal, and %s", domain.ErrRefused, prior.Key, decidedByPerson)
}

// prior is the task's ask of this key, which a repeated call finds again; a key that holds an ask of another kind
// than kind is refused.
func (a asks) prior(ctx context.Context, id domain.TaskID, key string, kind domain.AskKind) (domain.Ask, bool, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, false, err //nolint:wrapcheck // the store names the task
	}
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.Key == key })
	if i < 0 {
		return domain.Ask{}, false, nil
	}
	return list[i], true, sameKind(list[i], kind)
}

// Propose opens the change once per key, and keeps it as an ask the task never waits on.
func (a asks) Propose(ctx context.Context, id domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error) {
	known, t, err := a.opening(ctx, id, token, in.Key)
	if err != nil || known != nil {
		return deref(known), err
	}
	in.Task = id
	if in.Spec != nil {
		return a.proposeSpec(ctx, in, t)
	}
	if a.home == nil {
		return domain.Ask{}, fmt.Errorf("%w: the team home is not on a forge, so it takes no proposed change", domain.ErrRefused)
	}
	in.Branch, in.Change, err = a.home.propose(ctx, t, in, files)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
		return domain.Ask{}, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if err != nil {
		return domain.Ask{}, fmt.Errorf("propose a change for %s: %w", id, err)
	}
	return a.raise(ctx, in)
}

// opening is the ask of key when the task has one, else the task a new proposal is for, refused for a Try's.
func (a asks) opening(ctx context.Context, id domain.TaskID, token, key string) (*domain.Ask, domain.Task, error) {
	if !a.tokens.VerifyTask(id, token) {
		return nil, domain.Task{}, domain.ErrBadToken
	}
	prior, known, err := a.prior(ctx, id, key, domain.AskPropose)
	if err != nil {
		return nil, domain.Task{}, err
	}
	if known {
		return &prior, domain.Task{}, nil
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return nil, domain.Task{}, fmt.Errorf("propose a change for %s: %w", id, err)
	}
	if t.Measured() {
		return nil, domain.Task{}, fmt.Errorf("%w: this task is measured by a Try, which proposes nothing yet: put the change on your page", domain.ErrRefused)
	}
	return nil, t, nil
}

func deref(a *domain.Ask) domain.Ask {
	if a == nil {
		return domain.Ask{}
	}
	return *a
}

// raise keeps a proposal on its task, once per key, and puts it on the task's stream.
func (a asks) raise(ctx context.Context, in domain.Ask) (domain.Ask, error) {
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the task
	}
	return got, a.record(ctx, in.Task, got, domain.AskCreated)
}

// settle merges or deletes a held-out revert's branch as answered, then keeps the answer. The task waits on nothing,
// so it does not move.
func (a asks) settle(ctx context.Context, ask domain.Ask, answer string, by domain.Person) (domain.Ask, error) {
	merge := answer == domain.RevertAnswer
	switch {
	case ask.Answered:
		return ask, fmt.Errorf("ask %d of %s: %w: answered already", ask.ID, ask.Task, domain.ErrRefused)
	case !merge && answer != domain.KeepAnswer:
		return ask, fmt.Errorf("ask %d of %s: %w: answer %s or %s", ask.ID, ask.Task, domain.ErrRefused, domain.RevertAnswer, domain.KeepAnswer)
	case a.home == nil:
		return ask, fmt.Errorf("%w: the team home is not on a forge, so it has no revert to merge", domain.ErrRefused)
	}
	err := a.home.settle(ctx, ask.Branch, merge)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
		return ask, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if err != nil {
		return ask, fmt.Errorf("settle ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	got, err := a.db.AnswerAsk(ctx, ask.Task, ask.ID, answer, by)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the ask
	}
	return got, a.record(ctx, ask.Task, got, domain.AskAnswered)
}

// RepoSpec is the newest spec of the task's repository, for its agent to propose a change over.
func (a asks) RepoSpec(ctx context.Context, id domain.TaskID, token string) (domain.SettingsVersion, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.SettingsVersion{}, domain.ErrBadToken
	}
	if a.repoSpecs == nil {
		return domain.SettingsVersion{}, fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("the repo spec of %s: %w", id, err)
	}
	return a.repoSpecs.Current(ctx, t.Repo) //nolint:wrapcheck // the service names the spec
}

// proposeSpec keeps the proposed repository spec as an ask over its newest version, once the spec passes the checks a
// save makes. A task an event started gets the ask expiry, as its questions do.
func (a asks) proposeSpec(ctx context.Context, in domain.Ask, t domain.Task) (domain.Ask, error) {
	if a.repoSpecs == nil {
		return domain.Ask{}, fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
	}
	cur, err := a.repoSpecs.Current(ctx, t.Repo)
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the service names the spec
	}
	problems, err := a.repoSpecs.Check(ctx, in.Spec.Text)
	switch {
	case err != nil:
		return domain.Ask{}, err //nolint:wrapcheck // the service names the spec
	case len(problems) > 0:
		return domain.Ask{}, fmt.Errorf("%w: the proposed repo spec has problems: %s", domain.ErrRefused, problemsLine(problems))
	case in.Spec.Text == cur.Text:
		return domain.Ask{}, fmt.Errorf("%w: the proposed repo spec is the same as v%d", domain.ErrRefused, cur.N)
	}
	in.Spec = &domain.SpecChange{Base: cur.N, Text: in.Spec.Text}
	if t.StartedBy.Kind() == domain.PersonEvent && a.expiry > 0 {
		in.Expires = time.Now().Add(a.expiry)
	}
	return a.raise(ctx, in)
}

func problemsLine(problems []domain.SettingsProblem) string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = "line " + strconv.Itoa(p.Line) + ": " + p.Message
	}
	return strings.Join(out, "; ")
}

// decideSpec applies a spec proposal as the version after its base, or drops it. Apply on a spec that moved on past the
// base saves nothing and leaves the proposal stale.
func (a asks) decideSpec(ctx context.Context, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if err := a.specRefusal(ask, answer, by); err != nil {
		return ask, err
	}
	if answer != domain.ApplyAnswer {
		return a.answerSpec(ctx, ask, answer, by)
	}
	apply := func() error { return a.applySpec(ctx, ask, by) }
	if ask.Spec.File != "" {
		apply = func() error { return a.applyTaskSpec(ctx, ask, by, sight) }
	}
	var stale *domain.StaleSettingsError
	switch err := apply(); {
	case errors.As(err, &stale):
		got, answerErr := a.answerSpec(ctx, ask, domain.StaleAnswer, by)
		if answerErr != nil {
			return got, answerErr
		}
		if ask.Spec.File != "" {
			return got, fmt.Errorf("ask %d of %s: %w: stale, task spec %s moved on to v%d: %w", ask.ID, ask.Task, domain.ErrRefused, ask.Spec.File, stale.Newest, stale)
		}
		return got, fmt.Errorf("ask %d of %s: %w: stale, the repository spec moved on to v%d; edit it on the Repositories screen", ask.ID, ask.Task, domain.ErrRefused, stale.Newest)
	case err != nil:
		return ask, err
	}
	return a.answerSpec(ctx, ask, answer, by)
}

// specRefusal says why answer cannot settle the spec proposal ask, nil when it can.
func (a asks) specRefusal(ask domain.Ask, answer string, by domain.Person) error {
	task := ask.Spec.File != ""
	switch {
	case ask.Answered:
		return fmt.Errorf("ask %d of %s: %w: answered already", ask.ID, ask.Task, domain.ErrRefused)
	case ask.Expired(time.Now()):
		return fmt.Errorf("ask %d of %s: %w: unanswered, nobody answered in time", ask.ID, ask.Task, domain.ErrRefused)
	case answer != domain.ApplyAnswer && answer != domain.DropAnswer:
		return fmt.Errorf("ask %d of %s: %w: answer %s or %s", ask.ID, ask.Task, domain.ErrRefused, domain.ApplyAnswer, domain.DropAnswer)
	case task && answer == domain.ApplyAnswer && by.Kind() == domain.PersonService:
		return fmt.Errorf("ask %d of %s: %w: a person applies a task spec change, not a service token", ask.ID, ask.Task, domain.ErrRefused)
	case !task && a.repoSpecs == nil:
		return fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
	}
	return nil
}

func (a asks) applySpec(ctx context.Context, ask domain.Ask, by domain.Person) error {
	t, err := a.db.Load(ctx, ask.Task)
	if err != nil {
		return fmt.Errorf("apply ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	why, _, _ := strings.Cut(strings.TrimSpace(ask.Text), "\n")
	note := fmt.Sprintf("Applied ask #%d of task #%s: %s", ask.ID, ask.Task, why)
	_, err = a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: t.Repo, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by}})
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return fmt.Errorf("%w: the org settings now refuse the proposed repo spec: %s", domain.ErrRefused, problemsLine(invalid.Problems))
	}
	return err //nolint:wrapcheck // the service names the spec
}

func (a asks) answerSpec(ctx context.Context, ask domain.Ask, answer string, by domain.Person) (domain.Ask, error) {
	got, err := a.db.AnswerAsk(ctx, ask.Task, ask.ID, answer, by)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the ask
	}
	return got, a.record(ctx, ask.Task, got, domain.AskAnswered)
}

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
	case t.Spec != nil && cur.Text == "":
		return domain.Ask{}, fmt.Errorf("%w: task spec %s is not kept in moor yet, so it takes no proposal", domain.ErrRefused, cur.File)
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
func (a asks) applyTaskSpec(ctx context.Context, ask domain.Ask, by domain.Person, sight domain.Sight) error {
	c := ask.Spec
	note := strings.TrimSpace(ask.Text)
	t, err := a.db.Load(ctx, ask.Task)
	if err != nil {
		return fmt.Errorf("apply ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	if !t.State.Live() {
		return fmt.Errorf("ask %d of %s: %w: task %s is %s, so its spec takes no change from this proposal", ask.ID, ask.Task, domain.ErrRefused, t.ID, t.State)
	}
	if !strings.HasPrefix(c.File, domain.OwnSpecDir) {
		if err := savedGrantRefusal(a.taskSpecs, t, c.Text, sight); err != nil {
			return err
		}
		_, err := a.taskSpecs.Save(ctx, domain.TaskSpecSave{File: c.File, SettingsSave: domain.SettingsSave{Base: c.Base, Text: c.Text, Note: note, By: by}})
		return err //nolint:wrapcheck // the service names the spec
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
