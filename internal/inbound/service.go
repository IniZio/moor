package inbound

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Deps are the parts the service calls. Stop acts on the effects of an event once the transaction that made its
// tasks has committed, telling the runners of the tasks it superseded and the bridge of the new ones. Crons reads
// schedules, and Branches the default branch a schedule's or a Run's event names, which is left out of the event when
// Branches is nil or cannot read it.
type Deps struct {
	Store   Store
	Numbers Numbers
	Tasks   Starter
	Specs   Specs
	// SpecsAt reads the specs of the home at a ref, nil for a home that has none.
	SpecsAt func(ctx context.Context, ref string) ([]domain.SpecFile, error)
	// NewestHome reads the home's newest commit, which a task starts at; nil for a home that is no repository.
	NewestHome func(ctx context.Context) (domain.Commit, error)
	// HomeRepo is the repository the home is fetched from, empty for a home that is no repository.
	HomeRepo domain.Repo
	// TryHome refuses a Try whose home change cannot change what its arms run, nil to refuse none.
	TryHome func(ctx context.Context, refs domain.HomeRefs) error
	// Saved reads the saved versions a spec Try runs; nil while saved tasks are read from the home.
	Saved   SavedSpecs
	Allowed Allowed
	// Settled lists the repositories that have settings, which a thread's task with no repository is told moor works with;
	// nil tells it none.
	Settled  SettledRepos
	Link     Linker
	Crons    Crons
	Branches Branches
	// Callers serves a task's start of a saved task. Left nil, a task starts none.
	Callers Callers
	// RunText reads the saved task text a task runs: the Try's draft for a task that runs one, else the saved version it
	// started under. A task that a Try measures starts the saved tasks that text lists. Left nil, the live text lists them.
	RunText func(ctx context.Context, t domain.Task) (domain.TaskSpec, error)
	// Ahead names the run a started task waits behind. Left nil, an answer names none.
	Ahead Ahead
	// Waits moves a task to wait for the tasks it started. Left nil, a task waits for none.
	Waits Waits
	// Tries keeps the Trys started; nil when the portal keeps none.
	Tries Tries
	// OwnKey refuses a person a start by hand on a harness, empty for the default, whose agent key they lack, as
	// task.Service.OwnKey does; nil refuses none. A Try asks it of each arm before it starts any task.
	OwnKey func(ctx context.Context, by domain.Person, harness string) error
	Clock  task.Clock
	Config task.Config
	Stop   func(ctx context.Context, effects []task.Effect)
	Hands  Hands
	// Seen acknowledges a chat surface's line that started a task; nil acknowledges none.
	Seen Seen
	Log  *slog.Logger
	// Said keeps a chat surface's deliveries; nil when the portal reads none.
	Said SaidStore
	// Known tells whether a surface's person, an email, is a person of moor; nil knows everyone.
	Known func(ctx context.Context, p domain.Person) (bool, error)
	// Pulls reads the head of the pull request a mention starts a task on.
	Pulls PullHeads
	// People reads who a comment's writer is, before the transaction that starts their task.
	People People
	// Comments reads a waiting mention's comment again when its writer asks to start it.
	Comments Comments
	// Threads reads a thread's row with no transaction open, so a route reads the start it makes before it claims the
	// thread. Left nil, a route reads its start only once its first transaction found it needs one.
	Threads Threads
	// Line shows where a task's chat thread says it is, once a route that changed what that line says has committed; nil
	// shows nothing. A task service on a transaction runs no watcher, so a route keeps the changes it made.
	Line func(ctx context.Context, t domain.Task)
	// Cards shows a chat surface's people what a route decided; nil shows nothing.
	Cards Cards
	// Answers lets a line said in a thread answer the one question its task waits on, as a person does in the portal. Left
	// nil, a said line is always a steer. Answering sets it once the portal that answers is built.
	Answers Answers
}

type Service struct{ d Deps }

func New(d Deps) *Service {
	if d.Stop == nil {
		d.Stop = func(context.Context, []task.Effect) {}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d}
}

// Receive stores a delivery and starts a task for each task spec that hears it. A delivery whose id was stored
// before starts nothing and reports the tasks the first one started. A repository that Settings does not list
// starts nothing, and a spec that cannot fill its prompt from the event is passed over, with the reason in the
// delivery's outcome.
func (s *Service) Receive(ctx context.Context, in domain.Inbound) (domain.InboundResult, error) {
	if routes(in) {
		return s.receiveMention(ctx, in)
	}
	return s.receiveFor(ctx, in, s.matching)
}

// matcher lists the specs that hear a delivery, or says why none does.
type matcher func(ctx context.Context, in domain.Inbound) ([]domain.SpecFile, string, error)

func (s *Service) receiveFor(ctx context.Context, in domain.Inbound, match matcher) (domain.InboundResult, error) {
	h := s.hear(ctx, in, match)
	var res domain.InboundResult
	var effects []task.Effect
	err := s.d.Store.InTx(ctx, func(tx Tx) error {
		var err error
		res, effects, err = s.receive(ctx, tx, in, h)
		return err
	})
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("receive delivery %s: %w", in.DeliveryID, err)
	}
	s.d.Stop(context.WithoutCancel(ctx), effects)
	return res, nil
}

// heard is what a delivery starts, read before its transaction, since the transaction holds a connection and these
// reads take one of their own: the specs that hear it or why none does, and the task config with the settings read
// once. err is why they could not be read.
type heard struct {
	specs   []domain.SpecFile
	outcome string
	tasks   task.Config
	// refused is why no task can start on the delivery's repository, nil when one can.
	refused *domain.StartRefusedError
	err     error
}

func (s *Service) hear(ctx context.Context, in domain.Inbound, match matcher) heard {
	h := heard{tasks: s.d.Config}
	h.specs, h.outcome, h.err = match(ctx, in)
	if h.err != nil || len(h.specs) == 0 {
		return h
	}
	s.startAtNewest(ctx, h.specs)
	if h.refused, h.err = askAdmit(ctx, in, &h.tasks); h.err != nil || h.refused != nil {
		return h
	}
	if h.tasks.Harnesses == nil {
		return h
	}
	pick, err := h.tasks.Harnesses(ctx)
	if err != nil {
		h.err = fmt.Errorf("read the default harness: %w", err)
		return h
	}
	h.tasks.Harnesses = func(context.Context) (domain.Harnesses, error) { return pick, nil }
	return h
}

// startAtNewest has the specs' tasks start at the home's newest commit. When it cannot be read they get none, so each
// task's first start reads it again and its start record says why when that fails too.
func (s *Service) startAtNewest(ctx context.Context, specs []domain.SpecFile) {
	if s.d.NewestHome == nil {
		return
	}
	commit, err := s.d.NewestHome(ctx)
	if err != nil {
		s.d.Log.Warn("newest home commit not read", "err", err)
	}
	for i := range specs {
		specs[i].Commit = commit
	}
}

func (s *Service) receive(ctx context.Context, tx Tx, in domain.Inbound, h heard) (domain.InboundResult, []task.Effect, error) {
	first, err := tx.RecordInbound(ctx, s.stored(in))
	if err != nil {
		return domain.InboundResult{}, nil, fmt.Errorf("store the delivery: %w", err)
	}
	if !first {
		res, err := s.seen(ctx, tx, in)
		return res, nil, err
	}
	if h.err != nil {
		return domain.InboundResult{}, nil, h.err
	}
	res, effects := domain.InboundResult{Outcome: h.outcome}, []task.Effect(nil)
	if len(h.specs) > 0 {
		if res, effects, err = s.start(ctx, tx, in, h); err != nil {
			return res, nil, err
		}
	}
	if err := tx.FinishInbound(ctx, in.Source, in.DeliveryID, res.Outcome); err != nil {
		return res, nil, fmt.Errorf("finish the delivery: %w", err)
	}
	return res, effects, nil
}

func (s *Service) stored(in domain.Inbound) domain.InboundEvent {
	return domain.InboundEvent{Source: in.Source, DeliveryID: in.DeliveryID, Event: in.Event, Action: in.Action, ReceivedAt: s.d.Clock.Now(), Outcome: "received"}
}

func (s *Service) seen(ctx context.Context, tx Tx, in domain.Inbound) (domain.InboundResult, error) {
	ev, ids, err := tx.Inbound(ctx, in.Source, in.DeliveryID)
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("read the stored delivery: %w", err)
	}
	return domain.InboundResult{Duplicate: true, Tasks: ids, Outcome: ev.Outcome}, nil
}

// matching lists the specs that hear the delivery, or says why none does.
func (s *Service) matching(ctx context.Context, in domain.Inbound) ([]domain.SpecFile, string, error) {
	if in.Occurrence == nil {
		return nil, in.Ignored, nil
	}
	allowed, err := s.d.Allowed.Allowed(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("allowed repositories: %w", err)
	}
	if !slices.Contains(allowed, in.Occurrence.Incoming.Repo) {
		return nil, "ignored: " + domain.NotInstalled(in.Occurrence.Incoming.Repo.Path), nil
	}
	files, err := s.d.Specs.TaskSpecs(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("task specs: %w", err)
	}
	var out []domain.SpecFile
	for _, f := range files {
		if f.Valid() && f.Paused == nil && len(domain.RepositoriesNotAllowed(f.Spec, allowed)) == 0 && f.Spec.Applies(in.Occurrence.Incoming) {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, "ignored: no task spec hears it", nil
	}
	return out, "", nil
}

func (s *Service) start(ctx context.Context, tx Tx, in domain.Inbound, h heard) (domain.InboundResult, []task.Effect, error) {
	matched := h.specs
	if h.refused != nil {
		return refusedAll(matched, h.refused), nil, nil
	}
	tasks := task.New(tx, s.d.Clock, h.tasks)
	var res domain.InboundResult
	var effects []task.Effect
	var passed []string
	for _, f := range matched {
		prompts, err := f.Spec.FillInputs(in.Occurrence.Incoming.Payload, nil)
		if err != nil {
			passed = append(passed, fmt.Sprintf("%s: %v", f.Spec.Name, err))
			continue
		}
		id, err := tx.NextTaskID(ctx)
		if err != nil {
			return res, nil, fmt.Errorf("task number: %w", err)
		}
		out, err := tasks.StartByEvent(ctx, eventInput(id, in.Occurrence, f, prompts, ""))
		if err != nil {
			return res, nil, fmt.Errorf("start %s: %w", f.Spec.Name, err)
		}
		if err := tx.LinkInbound(ctx, in.Source, in.DeliveryID, out.Task.ID); err != nil {
			return res, nil, fmt.Errorf("start %s: %w", f.Spec.Name, err)
		}
		res.Tasks = append(res.Tasks, out.Task.ID)
		effects = append(effects, out.Effects...)
		effects = append(effects, task.Effect{Kind: task.Started, Task: out.Task.ID})
	}
	res.Outcome = outcomeOf(len(res.Tasks), len(matched), passed)
	return res, effects, nil
}

func eventInput(id domain.TaskID, occ *domain.Occurrence, f domain.SpecFile, p domain.Prompts, by domain.Person) task.EventInput {
	return task.EventInput{
		ID: id, Repo: occ.Incoming.Repo, Spec: domain.Spec{Name: f.Spec.Name, File: f.File}, HomeCommit: f.Commit, Event: occ.Event, Ref: occ.Ref, Commit: occ.Commit,
		Prompt: p.Prompt, ReviewPrompt: p.ReviewPrompt, By: by, TokenOwner: by, CancelInProgress: f.Spec.Concurrency.CancelInProgress,
		Harness: f.Spec.Harness, Model: f.Spec.Model, Boxes: f.Spec.Boxes, Forge: f.Spec.Forge, SpecVersion: f.Version, ByPerson: occ.ByPerson,
	}
}
