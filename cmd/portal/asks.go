package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

// asks keeps the questions a task's agent puts to a person, and moves the task to waiting and back.
type asks struct {
	tokens tokens
	db     *store.Store
	tasks  *task.Service
	home   proposer
	// repoSpecs keeps the repository specs a person applies a proposal to; expiry ends a proposal of a task no person who
	// decides started unanswered.
	repoSpecs *repospec.Service
	expiry    time.Duration
	taskSpecs *taskspec.Service
	settings  *settings.Service
	// trees tells whether a task gets a tree of a repository, as a start and forge_clone ask; nil gives none.
	trees func(context.Context, domain.Task) (func(repo string) bool, error)
	// specSaved hears each version of a saved spec an Apply saves, as by the person applying it; nil hears none.
	specSaved func(ctx context.Context, file string, v domain.SettingsVersion, by domain.Person, sight domain.Sight)
	// policy is the policy a task's Box proxy reads and its blocked requests, as reaching sets it.
	policy func(context.Context, domain.Task) (domain.Policy, []domain.BlockedRequest, error)
	// recorded hears each ask recorded on its task, as created or answered; nil hears none.
	recorded func(ctx context.Context, id domain.TaskID, ask domain.Ask, ev domain.AskEvent)
	// claim is the claim on the ask that Answer holds for the decision this value makes; zero outside one.
	claim store.DecisionClaim
	// homeRepo is the organisation home, the repository of a thread's task that owns none.
	homeRepo domain.Repo
	// reach is what a thread's link may name, and where to install the GitHub App for what it may not; zero takes no link.
	reach linkReach
	// channels is a Slack channel id as Slack shows it, id and name, which a slack line may name either way; nil knows its id alone.
	channels func(ctx context.Context, id string) (slack.ChannelRef, error)
	build    queueBuild
	// limits are the bounds a test sets short; zero takes the constants.
	limits askLimits
}

func newAsks(cfg config, db *store.Store, tasks *task.Service, home proposer, repoSpecs *repospec.Service, trees func(context.Context, domain.Task) (func(string) bool, error)) asks {
	return asks{newTokens(cfg.secretKey), db, tasks, home, repoSpecs, cfg.askExpiry, taskspec.New(db, taskSpecParser{}, systemClock{}), nil, trees, nil, nil, nil, store.DecisionClaim{}, cfg.home.repo, linkReach{}, nil, nil, cfg.askLimits}
}

func (a asks) Ask(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.Ask{}, domain.ErrBadToken
	}
	if t, err := a.db.Load(ctx, id); err != nil || t.WaitsForStarted() {
		return domain.Ask{}, cmp.Or(err, domain.ErrWaitsForStarted) //nolint:wrapcheck // the store names the task
	}
	in.Task = id
	_, known, err := a.prior(ctx, id, in.Key)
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

// answer moves the task first, so an answer to a task that no longer waits is refused and not kept. An ask that is
// not open is refused before that, so its answer cannot move a task that waits on a newer ask, or on another open one.
// An Apply grants only what sight, the sight of the person applying, could start a task on.
func (a asks) answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the store names the task
	}
	if got, done, err := a.decideKind(ctx, list, ask, answer, by, sight); done {
		return got, err
	}
	others := openBesides(list, ask)
	w, err := a.sealed(ctx)
	if err != nil {
		return domain.Ask{}, err
	}
	moving, cancel := context.WithTimeout(w, a.limits.saving())
	defer cancel()
	if _, err := a.tasks.Answered(moving, id, by, others); err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	got, err := a.answerAsk(ctx, id, ask, answer, "", by)
	if err != nil {
		return got, err
	}
	after, stop := afterAnswer(ctx)
	defer stop()
	if err := a.record(after, id, got, domain.AskAnswered); err != nil || others == 0 {
		return got, err
	}
	return got, a.lastAnswered(after, id, ask, by)
}

// decideKind settles an ask of a kind that the generic answer does not: it reports done with the ask and the error,
// or not done when the ask is a question, or none.
func (a asks) decideKind(ctx context.Context, list []domain.Ask, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, bool, error) {
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == ask })
	if i < 0 {
		return domain.Ask{}, false, nil
	}
	x := list[i]
	switch {
	case x.Superseded:
		return x, true, fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", ask, x.Task, domain.ErrRefused)
	case x.Kind != domain.AskQuestion && !by.Decides():
		return x, true, fmt.Errorf("ask %d of %s: %w: %s", ask, x.Task, domain.ErrRefused, decidedByPerson)
	case x.Spec != nil:
		got, err := a.decideSpec(ctx, x, answer, by, sight)
		return got, true, err
	case x.Revert():
		got, err := a.settle(ctx, x, answer, by)
		return got, true, err
	case x.Kind == domain.AskPropose:
		return x, true, fmt.Errorf("ask %d of %s: %w: a proposed change is merged or dropped on its page, %s", ask, x.Task, domain.ErrRefused, x.Change)
	}
	return domain.Ask{}, false, nil
}

// lastAnswered moves the task to running when ask, answered, was the last open one after all, and has a task that gave
// up its slot wait for one either way.
func (a asks) lastAnswered(ctx context.Context, id domain.TaskID, ask int64, by domain.Person) error {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return err //nolint:wrapcheck // the store names the task
	}
	open := openBesides(list, ask)
	if open > 0 {
		if t, err := a.db.Load(ctx, id); err != nil || !t.GaveUpSlot() {
			return err //nolint:wrapcheck // the store names the task
		}
	}
	if _, err := a.tasks.Answered(ctx, id, by, open); err != nil {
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

func (a asks) record(ctx context.Context, id domain.TaskID, ask domain.Ask, ev domain.AskEvent) error {
	if _, err := a.tasks.RecordAsk(ctx, id, domain.AskDataOf(ask, ev)); err != nil {
		return fmt.Errorf("record ask %d of %s: %w", ask.ID, id, err)
	}
	if a.recorded != nil {
		a.recorded(ctx, id, ask, ev)
	}
	return nil
}

// decidedByPerson is why only a person's own request decides a proposal.
const decidedByPerson = "a person decides a proposal, not the task's agent, its terminal or a service token: sign in as yourself to decide it"

// keyOver is the key of a call over version n of the document it changes, so the same call over a newer version is a new ask.
func keyOver(key string, n int) string { return fmt.Sprintf("%s@v%d", key, n) }

// prior is the task's ask of this key, which a repeated call finds again. The tools make each key from the call itself,
// so a question and a proposal never share one.
func (a asks) prior(ctx context.Context, id domain.TaskID, key string) (domain.Ask, bool, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, false, err //nolint:wrapcheck // the store names the task
	}
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.Key == key })
	if i < 0 {
		return domain.Ask{}, false, nil
	}
	return list[i], true, nil
}

// Propose opens the change once per key, and keeps it as an ask the task never waits on.
func (a asks) Propose(ctx context.Context, id domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	if in.Spec != nil {
		return a.proposeRepoSpec(ctx, t, in)
	}
	known, err := a.opening(ctx, t, &in, func(domain.Task) (domain.KeptProposal, error) {
		if a.home == nil {
			return domain.KeptProposal{}, errHomeNotOnForge
		}
		return domain.KeptProposal{Files: slices.Clone(files)}, nil
	})
	if err != nil || known != nil {
		return deref(known), err
	}
	in.Task = id
	if a.home == nil {
		return domain.Ask{}, errHomeNotOnForge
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

// errHomeNotOnForge refuses a proposed change of a home that is not on GitHub.
var errHomeNotOnForge = fmt.Errorf("%w: the organisation home is not on GitHub, so it takes no proposed change", domain.ErrRefused)

// proposingTask is the task a proposal is for, once its token holds and it loads.
func (a asks) proposingTask(ctx context.Context, id domain.TaskID, token string) (domain.Task, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.Task{}, domain.ErrBadToken
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return domain.Task{}, fmt.Errorf("propose a change for %s: %w", id, err)
	}
	return t, nil
}

// opening is the ask of in's key when t has one, else nil for a new proposal. A task a Try measures has no ask to open:
// the Try keeps the proposal that build makes for it, and the answer is what the call gets back. A key that is made
// over a version of the document is made so before the call.
func (a asks) opening(ctx context.Context, t domain.Task, in *domain.Ask, build func(domain.Task) (domain.KeptProposal, error)) (*domain.Ask, error) {
	prior, known, err := a.prior(ctx, t.ID, in.Key)
	if err != nil {
		return nil, err
	}
	switch {
	case known:
		return &prior, nil
	case t.WaitsForStarted():
		return nil, domain.ErrWaitsForStarted
	case t.Measured():
		return a.keep(ctx, t, *in, build)
	}
	return nil, nil
}

func deref(a *domain.Ask) domain.Ask {
	if a == nil {
		return domain.Ask{}
	}
	return *a
}

// raise keeps a proposal on its task, once per key, and puts it on the task's stream. A spec proposal is open until a
// person decides it, so the task waits on it as on a question.
func (a asks) raise(ctx context.Context, in domain.Ask) (domain.Ask, error) {
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the task
	}
	if got.Taskless() {
		return got, nil
	}
	if err := a.record(ctx, in.Task, got, domain.AskCreated); err != nil || !got.Open() {
		return got, err
	}
	if _, err := a.tasks.Asked(ctx, in.Task); err != nil {
		return got, fmt.Errorf("propose for %s: %w", in.Task, err)
	}
	return got, nil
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
		return ask, fmt.Errorf("%w: the organisation home is not on GitHub, so it has no revert to merge", domain.ErrRefused)
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	merging, cancel := context.WithTimeout(w, a.limits.saving())
	defer cancel()
	err = a.home.settle(merging, ask.Branch, merge)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
		return ask, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if err != nil {
		return ask, fmt.Errorf("settle ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	got, err := a.answerAsk(ctx, ask.Task, ask.ID, answer, "", by)
	if err != nil {
		return got, unrecorded(ctx, ask, "settled on GitHub", err)
	}
	after, stop := afterAnswer(ctx)
	defer stop()
	return got, a.record(after, ask.Task, got, domain.AskAnswered)
}

// RepoSpec is the newest spec of the task's repository, for its agent to propose a change over.
func (a asks) RepoSpec(ctx context.Context, id domain.TaskID, token string) (domain.SettingsVersion, error) {
	if !a.tokens.VerifyTask(id, token) {
		return domain.SettingsVersion{}, domain.ErrBadToken
	}
	if a.repoSpecs == nil {
		return domain.SettingsVersion{}, fmt.Errorf("%w: this portal keeps no repository settings", domain.ErrRefused)
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("the repo spec of %s: %w", id, err)
	}
	return a.newestRepoSpec(ctx, t)
}

func problemsLine(problems []domain.SettingsProblem) string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = "line " + strconv.Itoa(p.Line) + ": " + p.Message
	}
	return strings.Join(out, "; ")
}

// decideSpec applies a spec proposal as the version after its base, or drops it, and owes the agent the sentence that
// says which. Apply on a spec that moved on past the base saves nothing and leaves the proposal stale.
func (a asks) decideSpec(ctx context.Context, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if ask.Applied() && ask.Spec.Links() && answer == domain.ApplyAnswer {
		return a.relink(ctx, ask, by, sight)
	}
	if err := a.specRefusal(ask, answer); err != nil {
		return ask, err
	}
	switch {
	case ask.Taskless() && ask.Spec.Kind() == domain.SettingsKind:
		return a.decideSettings(ctx, ask, answer, by)
	case ask.Taskless():
		return a.decideSavedTask(ctx, ask, answer, by, sight)
	}
	t, err := a.db.Load(ctx, ask.Task)
	if err != nil {
		return ask, fmt.Errorf("decide ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	switch {
	case answer == domain.DropAnswer:
		return a.answerSpec(ctx, t, ask, answer, ask.Decided(answer, ask.Spec.Base, domain.AppliedReach{}), by)
	case ask.Spec.Repo.Complete():
		return a.applyThread(ctx, t, ask, answer, by, sight)
	}
	return a.applyDecided(ctx, t, ask, answer, by, sight)
}

// applyDecided applies the spec proposal ask of t as the version after its base, with Apply or with Allow for prompts
// here, which also adds the access it gives t on its own repository to what prompts there start with.
func (a asks) applyDecided(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	allow := answer == domain.AllowPromptsAnswer
	if allow {
		if err := a.promptsRefusal(t, ask); err != nil {
			return ask, err
		}
	}
	reach, next := a.reachOf(ctx, t, *ask.Spec)
	reads, err := a.treesGained(ctx, t, next)
	if err != nil {
		return ask, fmt.Errorf("decide ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	tell, err := a.saveApplied(w, t, ask, by, sight)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
		return a.staleSpec(ctx, t, ask, stale, by)
	case err != nil:
		return ask, err
	}
	line := a.decisionLine(w, t, ask, answer, reach, by)
	if next := domain.CloneLine(reads); next != "" {
		line += " " + next
	}
	got, err := a.answerSpec(ctx, t, ask, answer, line, by)
	if errors.As(err, new(answerWriteError)) {
		return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", ask.Spec.Base+1), err)
	}
	after, stop := afterAnswer(ctx)
	defer stop()
	tell(after)
	return got, err
}

// staleSpec keeps an Apply on a spec that moved on past the proposal's base as stale, and refuses it.
func (a asks) staleSpec(ctx context.Context, t domain.Task, ask domain.Ask, stale *domain.StaleSettingsError, by domain.Person) (domain.Ask, error) {
	got, err := a.answerSpec(ctx, t, ask, domain.StaleAnswer, ask.Decided(domain.StaleAnswer, stale.Newest, domain.AppliedReach{}), by)
	if err != nil {
		return got, err
	}
	switch ask.Spec.Kind() {
	case domain.SavedTaskKind, domain.TaskSpecKind:
		return got, fmt.Errorf("ask %d of %s: %w: stale, %s moved on to v%d: %w", ask.ID, ask.Task, domain.ErrRefused, ask.DocNoun(), stale.Newest, stale)
	case domain.SettingsKind:
		return got, fmt.Errorf("ask %d of %s: %w: stale, the organisation settings moved on to v%d: %w", ask.ID, ask.Task, domain.ErrRefused, stale.Newest, stale)
	case domain.RepoSpecKind:
	}
	return got, fmt.Errorf("ask %d of %s: %w: stale, the repository settings moved on to v%d; edit them on the Repositories screen: %w", ask.ID, ask.Task, domain.ErrRefused, stale.Newest, stale)
}

// specRefusal says why answer cannot settle the spec proposal ask, nil when it can.
func (a asks) specRefusal(ask domain.Ask, answer string) error {
	switch {
	case ask.Answered:
		return fmt.Errorf("ask %d of %s: %w: answered already", ask.ID, ask.Task, domain.ErrRefused)
	case ask.Expired(time.Now()):
		return fmt.Errorf("ask %d of %s: %w: unanswered, nobody answered in time", ask.ID, ask.Task, domain.ErrRefused)
	case answer == domain.AllowPromptsAnswer && ask.Taskless():
		return fmt.Errorf("ask %d of %s: %w: %s", ask.ID, ask.Task, domain.ErrRefused, domain.AllowPromptsOnly)
	case answer != domain.ApplyAnswer && answer != domain.DropAnswer && answer != domain.AllowPromptsAnswer:
		return fmt.Errorf("ask %d of %s: %w: answer %s or %s", ask.ID, ask.Task, domain.ErrRefused, domain.ApplyAnswer, domain.DropAnswer)
	}
	return a.kindRefusal(ask)
}

func (a asks) applySpec(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person) error {
	why, _, _ := strings.Cut(strings.TrimSpace(ask.Text), "\n")
	note := fmt.Sprintf("Applied ask #%d of task #%s: %s", ask.ID, ask.Task, why)
	repo, ok := t.SettingsRepo().Repo()
	if !ok {
		return fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoRepoSpecHere)
	}
	_, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by}})
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return fmt.Errorf("%w: the organisation settings now refuse the proposed text: %s", domain.ErrRefused, problemsLine(invalid.Problems))
	}
	return err //nolint:wrapcheck // the service names the spec
}

// answerSpec keeps a person's decision on a spec proposal of t, owes the agent decision while t lives, and moves t
// back to running when the proposal was the last ask it waited on.
func (a asks) answerSpec(ctx context.Context, t domain.Task, ask domain.Ask, answer, decision string, by domain.Person) (domain.Ask, error) {
	if !t.State.Live() {
		decision = ""
	}
	got, err := a.answerAsk(ctx, ask.Task, ask.ID, answer, decision, by)
	if err != nil {
		return got, err
	}
	after, cancel := afterAnswer(ctx)
	defer cancel()
	if err := a.record(after, ask.Task, got, domain.AskAnswered); err != nil || t.State != domain.Waiting {
		return got, err
	}
	return got, a.lastAnswered(after, ask.Task, ask.ID, by)
}
