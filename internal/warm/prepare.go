package warm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type Tasks interface {
	NextTaskID(ctx context.Context) (domain.TaskID, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	StartPrepare(ctx context.Context, p domain.PrepareStart) error
	WithdrawPrepare(ctx context.Context, id domain.TaskID) (bool, error)
}

// startGrace is how long after its claim a state may wait for its task to be stored. Past it the portal that claimed it
// died in between, and the claim is made again.
const startGrace = time.Minute

const preparePrompt = `Prepare this repository, so that later tasks start in a Box where its setup command has already run.

1. Call box_start with the name main, and without fresh. It runs the repository's setup command, saves what setup made, and runs setup a second time to check the saved state. While it answers that main is still starting, call it again the same way. Do nothing else in the Box before it answers whether setup worked.
2. If box_start says setup worked, go to step 4.
3. If it says setup failed, read the output. When it says the state could not be saved, change nothing and go to step 4. Otherwise find, in the Box, a setup command that works when it runs a first time and again a second time. Change nothing in the repository to get there. Then call propose with no arguments to read the repository's settings, and call it again with target repo_spec and the whole settings with your setup command in them. A person applies the change, and a new task then prepares the repository.
4. Publish one short report: whether the repository is prepared, which setup command ran, how long it took, and, when it failed, the cause in one or two sentences and the command you proposed.
`

var Preparer = domain.EventPerson(domain.SetupSource)

// PrepareWith has the service start a Prepare task through tasks for each queued row, one at a time on a machine, in
// place of a build. Call it before Start.
func (s *Service) PrepareWith(tasks Tasks) { s.tasks, s.prepares = tasks, true }

// SettleWith has the service queue builds, and still bring the states of the Prepare tasks started before to their end.
func (s *Service) SettleWith(tasks Tasks) { s.tasks, s.prepares = tasks, false }

// nothingToRun says the repository gets no state: it has no setup line and, for a build, no patches.
func (s *Service) nothingToRun(h HomeRepo) bool { return h.Bare() || s.prepares && h.Setup == "" }

func anyHead(domain.WarmHead) bool { return true }

// queueAll queues the key of every repository on its machines first, then starts the Prepare due on each machine, so
// the most recently used repository goes first whichever was queued first.
func (s *Service) queueAll(ctx context.Context, on places, used time.Time, when func(domain.WarmHead) bool) error {
	var errs []error
	machines := map[domain.RunnerID]bool{}
	for repo, ms := range on {
		errs = append(errs, s.queueOn(ctx, repo, ms, used, when))
		for _, m := range ms {
			machines[m] = true
		}
	}
	for m := range machines {
		errs = append(errs, s.startNext(ctx, m))
	}
	return errors.Join(errs...)
}

func (s *Service) building(ctx context.Context, machine domain.RunnerID) (domain.WarmRow, bool, error) {
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	i := slices.IndexFunc(rows, func(w domain.WarmRow) bool { return w.Phase == domain.WarmBuilding })
	if err != nil || i < 0 {
		return domain.WarmRow{}, false, err //nolint:wrapcheck // the store names the machine
	}
	return rows[i], true, nil
}

// startNext starts the Prepare task of the machine's most recently used repository that waits for one, when no Prepare
// works there. One that only waits for a person holds back its own repository alone.
func (s *Service) startNext(ctx context.Context, machine domain.RunnerID) error {
	if !s.prepares {
		return nil
	}
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	if err != nil {
		return fmt.Errorf("warm states of %s: %w", machine, err)
	}
	waits, busy, err := s.waiting(ctx, rows)
	box := s.boxNow(ctx, machine)
	if err != nil || busy || box == "" && s.cfg.BoxImage != "" {
		return err
	}
	rows = slices.DeleteFunc(rows, func(r domain.WarmRow) bool { return r.Phase != domain.WarmQueued || waits[r.Repo] })
	slices.SortStableFunc(rows, func(a, b domain.WarmRow) int { return b.UsedAt.Compare(a.UsedAt) })
	var errs []error
	for _, r := range rows {
		started, err := s.startQueued(ctx, r, box)
		errs = append(errs, err)
		if started {
			break
		}
	}
	return errors.Join(errs...)
}

// waiting are the repositories of rows whose Prepare waits for a person, and busy says a Prepare of any works.
func (s *Service) waiting(ctx context.Context, rows []domain.WarmRow) (waits map[domain.Repo]bool, busy bool, err error) {
	waits = map[domain.Repo]bool{}
	for _, r := range rows {
		t, stored, err := s.taskOf(ctx, r)
		live := stored && t.State.Live()
		if err != nil || r.Phase.UnderWay() || live && t.State != domain.Waiting {
			return nil, true, err
		}
		if live {
			waits[r.Repo] = true
		}
	}
	return waits, false, nil
}

func (s *Service) startQueued(ctx context.Context, r domain.WarmRow, box string) (bool, error) {
	home, err := s.cfg.Home.Repository(r.HomeCommit, r.Repo)
	if err != nil {
		return false, fmt.Errorf("the organisation's home for %s: %w", r.Repo, err)
	}
	if r.Box != box || home.Setup == "" {
		return false, s.cfg.Store.DropQueuedWarm(ctx, r.Repo, r.Machine) //nolint:wrapcheck // the store names the state
	}
	r.QueuedAt = s.cfg.Clock.Now()
	return s.prepare(ctx, r, home.Setup, Preparer, domain.Prepare{}, s.cfg.Store.ClaimWarm)
}

// withdrawOld cancels each Prepare moor started whose setup has not ended and whose machine has another Box image now,
// since Advance would fail its state however long setup took. One that saves or checks is left to end, soon after.
func (s *Service) withdrawOld(ctx context.Context) error {
	if !s.prepares {
		return nil
	}
	rows, err := s.cfg.Store.AllWarm(ctx)
	if err != nil {
		return fmt.Errorf("warm states: %w", err)
	}
	on, err := s.inputsOn(ctx, domain.WarmInputs{})
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		if now, known := on(r.Machine); r.Phase == domain.WarmPreparing && known && now.Box != r.Box {
			errs = append(errs, s.withdraw(ctx, r))
		}
	}
	return errors.Join(errs...)
}

// withdraw drops the row too: a failed one would keep its key from being prepared after a return to that image.
func (s *Service) withdraw(ctx context.Context, r domain.WarmRow) error {
	t, stored, err := s.taskOf(ctx, r)
	if err != nil || !stored || !t.State.Live() || t.StartedBy != Preparer {
		return err
	}
	if gone, err := s.tasks.WithdrawPrepare(ctx, t.ID); err != nil || !gone {
		return err //nolint:wrapcheck // the task service names the task
	}
	s.cfg.Log.Info("prepare task withdrawn: the Box image changed", "repo", r.Repo, "machine", r.Machine, "task", t.ID)
	_, err = s.move(ctx, r, domain.PrepareStep{From: r.Phase, Failure: "the Box image changed before setup ended"})
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return s.cfg.Store.DropWarm(ctx, r.Repo, r.Machine, []string{r.Key}) //nolint:wrapcheck // the store names the state
}

// prepare claims the row w through claim and starts its Prepare task, whose mark keeps the thread and the Apply of asked
// that queued it. The row is claimed first, so of two replicas one starts a task.
func (s *Service) prepare(ctx context.Context, w domain.WarmRow, setup string, by domain.Person, asked domain.Prepare, claim func(context.Context, domain.WarmRow) (bool, error)) (bool, error) {
	id, err := s.tasks.NextTaskID(ctx)
	if err != nil {
		return false, fmt.Errorf("number the Prepare task of %s: %w", w.Repo, err)
	}
	w.Phase, w.Task = domain.WarmPreparing, id
	if claimed, err := claim(ctx, w); err != nil || !claimed {
		return false, err
	}
	err = s.tasks.StartPrepare(ctx, domain.PrepareStart{
		ID: id, Repo: w.Repo, Commit: w.Commit, By: by, Prompt: preparePrompt,
		Mark: domain.Prepare{Machine: w.Machine, Key: w.Key, Setup: setup, Asked: asked.Asked, Apply: asked.Apply},
	})
	if err != nil {
		return false, fmt.Errorf("start the Prepare task of %s on %s: %w", w.Repo, w.Machine, err)
	}
	s.cfg.Log.Info("prepare task started", "repo", w.Repo, "machine", w.Machine, "task", id, "commit", w.Commit.Short())
	return true, nil
}

func (s *Service) free(ctx context.Context, w domain.WarmRow) (bool, error) {
	rows, err := s.cfg.Store.WarmStates(ctx, w.Repo, w.Machine)
	if err != nil {
		return false, fmt.Errorf("warm states of %s on %s: %w", w.Repo, w.Machine, err)
	}
	for _, r := range rows {
		if r.Phase.UnderWay() {
			return false, nil
		}
		if t, stored, err := s.taskOf(ctx, r); err != nil || stored && t.State.Live() {
			return false, err
		}
	}
	return true, nil
}

func (s *Service) taskOf(ctx context.Context, w domain.WarmRow) (t domain.Task, stored bool, err error) {
	if w.Task == "" {
		return t, false, nil
	}
	t, err = s.tasks.Load(ctx, w.Task)
	if errors.Is(err, domain.ErrNotFound) {
		return t, false, nil
	}
	if err != nil {
		return t, false, fmt.Errorf("the Prepare task %s: %w", w.Task, err)
	}
	return t, true, nil
}

func (s *Service) Preparation(ctx context.Context, t domain.Task) (domain.WarmRow, error) {
	if t.Prepare == nil {
		return domain.WarmRow{}, domain.ErrNotFound
	}
	rows, err := s.cfg.Store.WarmStates(ctx, t.Repo, t.Prepare.Machine)
	if err != nil {
		return domain.WarmRow{}, fmt.Errorf("the state task %s makes: %w", t.ID, err)
	}
	i := slices.IndexFunc(rows, func(r domain.WarmRow) bool { return r.Key == t.Prepare.Key && r.Task == t.ID })
	if i < 0 {
		return domain.WarmRow{}, fmt.Errorf("the state task %s makes: %w", t.ID, domain.ErrNotFound)
	}
	return rows[i], nil
}

// Advance records step st of the state the task makes. Setup that ran in another Box image than the key names fails it.
func (s *Service) Advance(ctx context.Context, t domain.Task, st domain.PrepareStep) (domain.WarmRow, error) {
	row, err := s.Preparation(ctx, t)
	if err != nil {
		return row, err
	}
	if row.Phase == domain.WarmPreparing && st.Failure == "" {
		if st.Failure, err = s.otherBox(ctx, row); err != nil {
			return row, err
		}
	}
	return s.move(ctx, row, st)
}

// otherBox is why the Box image of the row's machine is not the one its key names, empty when it is. It is an error
// while the runner has not told its image, as after an update.
func (s *Service) otherBox(ctx context.Context, row domain.WarmRow) (string, error) {
	on, err := s.inputsOn(ctx, domain.WarmInputs{Repo: row.Repo})
	if err != nil {
		return "", err
	}
	now, known := on(row.Machine)
	switch {
	case !known:
		return "", fmt.Errorf("host %s has not told its Box image yet", row.Machine)
	case now.Box != row.Box:
		return "the Box image changed before this task ran setup", nil
	}
	return "", nil
}

func (s *Service) move(ctx context.Context, row domain.WarmRow, st domain.PrepareStep) (domain.WarmRow, error) {
	next, ok := row.Prepared(st, s.cfg.Clock.Now())
	if !ok {
		return row, nil
	}
	moved, err := s.cfg.Store.MoveWarm(ctx, st.From, next)
	if err != nil {
		return row, err //nolint:wrapcheck // the store names the state
	}
	if !moved {
		return s.Preparation(ctx, domain.Task{ID: row.Task, Repo: row.Repo, Prepare: &domain.Prepare{Machine: row.Machine, Key: row.Key}})
	}
	s.cfg.Log.Info("warm state moved", "repo", row.Repo, "machine", row.Machine, "task", row.Task, "from", st.From, "to", next.Phase, "failure", next.Failure)
	return next, nil
}

// Saves settles the machine's states whose task is gone, and lists the tasks whose save or check is unanswered.
func (s *Service) Saves(ctx context.Context, machine domain.RunnerID) ([]domain.TaskID, error) {
	if s.tasks == nil {
		return nil, nil
	}
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	if err != nil {
		return nil, fmt.Errorf("warm states of %s: %w", machine, err)
	}
	var out []domain.TaskID
	for _, r := range rows {
		if !r.Phase.Preparing() {
			continue
		}
		gone, err := s.settle(ctx, r)
		switch {
		case err != nil:
			return nil, err
		case gone:
			s.background(func(ctx context.Context) error {
				s.tellEndOf(ctx, r.Task)
				return s.queue(ctx, r.Repo, []domain.RunnerID{machine}, time.Time{})
			})
		case r.Phase != domain.WarmPreparing:
			out = append(out, r.Task)
		}
	}
	return out, nil
}

// settle fails a state whose task ended before it was offered, drops one whose task was never stored, and says whether
// it did either.
func (s *Service) settle(ctx context.Context, r domain.WarmRow) (bool, error) {
	t, stored, err := s.taskOf(ctx, r)
	if err != nil || stored && t.State.Live() || !stored && s.cfg.Clock.Now().Sub(r.QueuedAt) < startGrace {
		return false, err
	}
	if _, err := s.move(ctx, r, domain.PrepareStep{From: r.Phase, Failure: "its task ended before the state was ready"}); err != nil || stored {
		return true, err
	}
	return true, s.cfg.Store.DropWarm(ctx, r.Repo, r.Machine, []string{r.Key}) //nolint:wrapcheck // the store names the state
}

// TaskEnded settles the state of a Prepare task that ended, then prepares again for a key that changed while it ran, or
// the next repository that waits on its machine. One that now waits for a person lets that next one start too.
func (s *Service) TaskEnded(t domain.Task) {
	if s.tasks == nil || t.Prepare == nil {
		return
	}
	if t.State == domain.Waiting {
		s.background(func(ctx context.Context) error { return s.startNext(ctx, t.Prepare.Machine) })
		return
	}
	if t.State.Live() {
		return
	}
	s.background(func(ctx context.Context) error {
		row, err := s.Preparation(ctx, t)
		if err == nil && row.Phase.Preparing() {
			_, err = s.settle(ctx, row)
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		s.tellEnd(ctx, t)
		return s.queue(ctx, t.Repo, []domain.RunnerID{t.Prepare.Machine}, time.Time{})
	})
}

// EndedWith has the service tell fn how the Prepares one Apply of a thread's setup line queued ended, once each is ready
// or failed. The end of each of them reads the states of all, so the last to end tells, and a deploy in between loses
// nothing. It then tells the ends a stopped portal heard and did not tell, so call it after Start. fn may hear an Apply
// more than once, and says each Apply's end once itself.
func (s *Service) EndedWith(fn func(ctx context.Context, end domain.PrepareEnd)) {
	s.ended.Store(&fn)
	s.background(s.tellUntold)
}

// tellUntold tells each ended Apply again: a portal that stopped before telling heard the move once, and no move repeats.
func (s *Service) tellUntold(ctx context.Context) error {
	if s.tasks == nil {
		return nil
	}
	rows, err := s.cfg.Store.AllWarm(ctx)
	if err != nil {
		return fmt.Errorf("warm states: %w", err)
	}
	seen := map[domain.TaskID]bool{}
	for _, r := range rows {
		if r.Task != "" && !r.Phase.UnderWay() && !seen[r.Task] {
			seen[r.Task] = true
			s.tellEndOf(ctx, r.Task)
		}
	}
	return nil
}

func (s *Service) tellEndOf(ctx context.Context, id domain.TaskID) {
	t, err := s.tasks.Load(ctx, id)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			s.cfg.Log.Warn("the end of an Apply's Prepares not read", "task", id, "err", err)
		}
		return
	}
	if t.Prepare != nil && !t.State.Live() {
		s.tellEnd(ctx, t)
	}
}

// tellEnd tells the hook of EndedWith how the Prepares of the Apply that queued t ended, once none is under way.
func (s *Service) tellEnd(ctx context.Context, t domain.Task) {
	fn := s.ended.Load()
	if fn == nil || t.Prepare.Asked == "" {
		return
	}
	end, err := s.applyEnd(ctx, t)
	if err != nil {
		s.cfg.Log.Warn("the end of an Apply's Prepares not read", "task", t.ID, "err", err)
		return
	}
	if end.Machines > 0 {
		(*fn)(ctx, end)
	}
}

// applyEnd counts the states of the repository that the Prepares of t's Apply make, and gives no machine while one of
// them is under way. t, which has ended, counts failed when its state is gone, as the tidy drops one: no task starts from it.
func (s *Service) applyEnd(ctx context.Context, t domain.Task) (domain.PrepareEnd, error) {
	all, err := s.cfg.Store.AllWarm(ctx)
	if err != nil {
		return domain.PrepareEnd{}, fmt.Errorf("warm states: %w", err)
	}
	end := domain.PrepareEnd{Thread: t.Prepare.Asked, Apply: t.Prepare.Apply, Repo: t.Repo, Task: t.ID}
	own := false
	for _, row := range all {
		if row.Task == "" || repoKey(row.Repo) != repoKey(t.Repo) {
			continue
		}
		same, err := s.sameApply(ctx, row.Task, t)
		switch {
		case err != nil:
			return end, err
		case !same:
			continue
		case row.Phase != domain.WarmReady && row.Phase != domain.WarmFailed:
			return domain.PrepareEnd{}, nil
		case row.Phase == domain.WarmFailed:
			end.Failed++
		}
		own = own || row.Task == t.ID
		end.Machines++
	}
	if !own {
		end.Machines++
		end.Failed++
	}
	return end, nil
}

// sameApply says whether the Prepare task id was queued by the Apply that queued t.
func (s *Service) sameApply(ctx context.Context, id domain.TaskID, t domain.Task) (bool, error) {
	other := t
	if id != t.ID {
		var err error
		if other, err = s.tasks.Load(ctx, id); err != nil {
			return false, fmt.Errorf("the Prepare task %s: %w", id, err)
		}
	}
	return other.Prepare != nil && other.Prepare.Asked == t.Prepare.Asked && other.Prepare.Apply == t.Prepare.Apply, nil
}

// Changed prepares a repository whose settings were saved, on each machine that ran a task on it lately.
func (s *Service) Changed(repo domain.Repo) {
	s.background(func(ctx context.Context) error {
		byRepo, err := s.recent(ctx)
		if err != nil || len(byRepo[repo]) == 0 {
			return err
		}
		return s.queue(ctx, repo, byRepo[repo], time.Time{})
	})
}
