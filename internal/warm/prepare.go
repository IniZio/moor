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

// PrepareWith has the service start a Prepare task through tasks wherever it queued a build. Call it before Start. The
// builds queued before are still given to their machines.
func (s *Service) PrepareWith(tasks Tasks) { s.tasks, s.prepares = tasks, true }

// SettleWith has the service queue builds, and still bring the states of the Prepare tasks started before to their end.
func (s *Service) SettleWith(tasks Tasks) { s.tasks, s.prepares = tasks, false }

// nothingToRun says the repository gets no state: it has no setup line and, for a build, no patches.
func (s *Service) nothingToRun(h HomeRepo) bool { return h.Bare() || s.prepares && h.Setup == "" }

// prepare claims the row w and starts its Prepare task, whose mark keeps the thread and the Apply of asked that queued it,
// unless the machine has the key or a Prepare task of the repository still lives there. The row is claimed first, so of
// two replicas one starts a task.
func (s *Service) prepare(ctx context.Context, w domain.WarmRow, setup string, by domain.Person, asked domain.Prepare) (bool, error) {
	if free, err := s.free(ctx, w); err != nil || !free {
		return false, err
	}
	id, err := s.tasks.NextTaskID(ctx)
	if err != nil {
		return false, fmt.Errorf("number the Prepare task of %s: %w", w.Repo, err)
	}
	w.Phase, w.Task = domain.WarmPreparing, id
	if added, err := s.cfg.Store.QueueWarm(ctx, w); err != nil || !added {
		return false, err //nolint:wrapcheck // the store names the state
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
	rebuild := domain.BaseKey(w.Key) != w.Key
	for _, r := range rows {
		if r.Phase.UnderWay() || !rebuild && r.Phase != domain.WarmQueued && domain.BaseKey(r.Key) == w.Key {
			return false, nil
		}
		if live, _, err := s.taskOf(ctx, r); err != nil || live {
			return false, err
		}
	}
	return true, nil
}

func (s *Service) taskOf(ctx context.Context, w domain.WarmRow) (live, stored bool, err error) {
	if w.Task == "" {
		return false, false, nil
	}
	t, err := s.tasks.Load(ctx, w.Task)
	if errors.Is(err, domain.ErrNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("the Prepare task %s: %w", w.Task, err)
	}
	return t.State.Live(), true, nil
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
		return "", fmt.Errorf("machine %s has not told its Box image yet", row.Machine)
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
	live, stored, err := s.taskOf(ctx, r)
	if err != nil || live || !stored && s.cfg.Clock.Now().Sub(r.QueuedAt) < startGrace {
		return false, err
	}
	if _, err := s.move(ctx, r, domain.PrepareStep{From: r.Phase, Failure: "its task ended before the state was ready"}); err != nil || stored {
		return true, err
	}
	return true, s.cfg.Store.DropWarm(ctx, r.Repo, r.Machine, []string{r.Key}) //nolint:wrapcheck // the store names the state
}

// TaskEnded settles the state of a Prepare task that ended, then prepares again for a key that changed while it ran.
func (s *Service) TaskEnded(t domain.Task) {
	if s.tasks == nil || t.Prepare == nil || t.State.Live() {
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
