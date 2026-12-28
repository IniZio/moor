package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var (
	ErrBadInput    = errors.New("bad input")
	ErrIDTaken     = errors.New("task id taken by different inputs")
	ErrStaleReport = errors.New("report for an older run")
)

// IDTakenError is a start whose id names a task made from other inputs, with the name of each input that differs.
type IDTakenError struct {
	ID      domain.TaskID
	Differs []string
}

func (e *IDTakenError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrIDTaken, e.ID, strings.Join(e.Differs, ", "))
}

func (e *IDTakenError) Is(target error) bool { return target == ErrIDTaken }

const defaultAttempts = 5

type Service struct {
	store   Store
	clock   Clock
	cfg     Config
	onMoved []func(context.Context, domain.Task, domain.State)
	onHeld  []func(context.Context, domain.Task)
}

// NotifyHeld adds what runs once after an operation that moves no task between states notes that a task gave up its slot, got it back, or that its model
// host's usage limit began, changed or cleared: what a thread's line says of a task that none of its moves between states
// tells. It runs with the task as saved. Add it before the service takes calls.
func (s *Service) NotifyHeld(fn func(ctx context.Context, t domain.Task)) {
	s.onHeld = append(s.onHeld, fn)
}

// NotifyMoved adds what runs once after an operation moves a task, with the task as saved and the state it left. A
// repeat that finds the task moved already does not run it again. Add it before the service takes calls.
func (s *Service) NotifyMoved(fn func(ctx context.Context, t domain.Task, from domain.State)) {
	s.onMoved = append(s.onMoved, fn)
}

func New(store Store, clock Clock, cfg Config) *Service {
	if cfg.Attempts <= 0 {
		cfg.Attempts = defaultAttempts
	}
	if cfg.Blobs == nil {
		cfg.Blobs = domain.NoBlobs{}
	}
	return &Service{store: store, clock: clock, cfg: cfg}
}

// env is one attempt's view of time and limits. A decision is a pure function of a task and an env.
type env struct {
	now time.Time
	cfg Config
}

func (s *Service) env() env { return env{now: s.clock.Now(), cfg: s.cfg} }

func (e env) flow(t domain.Task) domain.Flow { return t.Flow(e.cfg.Answerable) }

type row struct {
	kind domain.EventKind
	data any
}

// decision is the new task, the rows to record (none means no change) and the effects to report.
type decision struct {
	task     domain.Task
	rows     []row
	result   *domain.ResultVersion
	included []domain.ResultVersion
	page     []byte
	withdraw []domain.Withdrawal
	spec     *domain.TaskSpecWrite
	effects  []Effect
	// write saves a task that changed with no row to record, such as one whose idle time stopped.
	write bool
	// takes is the task whose chat thread a created task takes over.
	takes domain.TaskID
}

type decide func(ctx context.Context, e env, t domain.Task) (decision, error)

// apply loads the task, decides, and saves, reading again when another writer got in first.
func (s *Service) apply(ctx context.Context, id domain.TaskID, fn decide) (Outcome, error) {
	var out Outcome
	err := s.retry(fmt.Sprintf("task %s", id), func() error {
		var err error
		out, err = s.attempt(ctx, id, fn)
		return err
	}, domain.ErrStaleVersion)
	from, moved := movedFrom(out)
	switch {
	case err != nil:
	case moved:
		for _, fn := range s.onMoved {
			fn(ctx, out.Task, from)
		}
	case notesHeld(out):
		for _, fn := range s.onHeld {
			fn(ctx, out.Task)
		}
	}
	return out, err
}

// heldPhases are the phases of the notes that tell a thread's line something a move between states does not.
var heldPhases = []string{domain.PhaseParked, domain.PhaseSlotBack, domain.PhaseModelLimit}

// notesHeld reads whether an outcome's events hold a note of one of heldPhases.
func notesHeld(out Outcome) bool {
	for _, ev := range out.Events {
		var d domain.NoteData
		if ev.Kind != domain.KindNote || json.Unmarshal(ev.Data, &d) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(d.Text); slices.Contains(heldPhases, phase) {
			return true
		}
	}
	return false
}

// movedFrom reads the state an outcome's task left, when the outcome moved it.
func movedFrom(out Outcome) (domain.State, bool) {
	for _, ev := range out.Events {
		var d domain.StateData
		if ev.Kind != domain.KindState || json.Unmarshal(ev.Data, &d) != nil {
			continue
		}
		from, err := domain.ParseState(d.From)
		return from, err == nil
	}
	return 0, false
}

func (s *Service) attempt(ctx context.Context, id domain.TaskID, fn decide) (Outcome, error) {
	t, err := s.store.Load(ctx, id)
	if err != nil {
		return Outcome{}, fmt.Errorf("load task %s: %w", id, err)
	}
	e := s.env()
	d, err := fn(ctx, e, t)
	if err != nil {
		return Outcome{}, err
	}
	if len(d.rows) == 0 && !d.write {
		return Outcome{Task: t, Effects: d.effects}, nil
	}
	return s.commit(ctx, e, d, false)
}

func (s *Service) commit(ctx context.Context, e env, d decision, create bool) (Outcome, error) {
	events, err := eventRows(d.task, d.rows, e.now)
	if err != nil {
		return Outcome{}, err
	}
	d.task.LastSeq += int64(len(events))
	saved, err := s.store.Save(ctx, domain.TaskWrite{Task: d.task, Create: create, Events: events, Result: d.result, Included: d.included, Page: d.page, Withdraw: d.withdraw, Spec: d.spec, TakesThreadOf: d.takes})
	if err != nil {
		return Outcome{}, fmt.Errorf("save task %s: %w", d.task.ID, err)
	}
	return Outcome{Task: saved, Events: events, Effects: d.effects}, nil
}

func eventRows(t domain.Task, rows []row, now time.Time) ([]domain.EventRow, error) {
	events := make([]domain.EventRow, 0, len(rows))
	for i, r := range rows {
		data, err := json.Marshal(r.data)
		if err != nil {
			return nil, fmt.Errorf("encode %s event: %w", r.kind, err)
		}
		events = append(events, domain.EventRow{Task: t.ID, Seq: t.LastSeq + int64(i) + 1, At: now, Kind: r.kind, Data: data})
	}
	return events, nil
}

// retry runs fn again while it fails with one of again, up to the configured attempts.
func (s *Service) retry(what string, fn func() error, again ...error) error {
	var err error
	for range s.cfg.Attempts {
		err = fn()
		if err == nil || !slices.ContainsFunc(again, func(target error) bool { return errors.Is(err, target) }) {
			return err
		}
	}
	return fmt.Errorf("%s: gave up after %d attempts: %w", what, s.cfg.Attempts, err)
}
