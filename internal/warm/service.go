// Package warm decides when a machine builds a repository's warm state and which one a task starts from. The runner
// builds and starts. The queue is here, in the store, so every replica can add to it and only a machine's link holder
// takes from it.
package warm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// BuildWindow is how long after its last task there a repository keeps being built on a machine, so a push builds it.
const BuildWindow = 30 * 24 * time.Hour

type Config struct {
	Store Store
	Forge Forge
	Home  Home
	// NewestHome reads the home's newest commit, which each prepare is made at; nil for a home that is no repository.
	NewestHome func(ctx context.Context) (domain.Commit, error)
	Allowed    Allowed
	// Machines is optional. Without it a repository joining the allowed list builds nowhere.
	Machines Machines
	// Mirrors is optional. Without it the Repositories screen shows no git mirror.
	Mirrors Mirrors
	Clock   Clock
	// BoxImage is the toolbox image the portal names for tasks, part of every key.
	BoxImage string
	Log      *slog.Logger
}

type Service struct {
	cfg Config
	ctx context.Context
	wg  sync.WaitGroup
	// tasks reads Prepare tasks, and with prepares set starts them in place of queuing builds.
	tasks    Tasks
	prepares bool
	// ended hears how the Prepares of a thread's Apply ended, as EndedWith sets it.
	ended atomic.Pointer[func(ctx context.Context, end domain.PrepareEnd)]
}

func New(cfg Config) *Service {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{cfg: cfg, ctx: context.Background()}
}

// Start makes ctx the one the background queuing runs on and sweeps once, since a new toolbox image changes every
// key. Wait waits for what is under way.
func (s *Service) Start(ctx context.Context) {
	s.ctx = ctx
	s.Soon()
}

func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) background(fn func(ctx context.Context) error) {
	s.wg.Go(func() {
		if err := fn(s.ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.cfg.Log.Warn("warm state", "err", err)
		}
	})
}

// Soon sweeps in the background, as a home push does.
func (s *Service) Soon() { s.background(s.Sweep) }

// Sweep queues a build of the current key for each allowed repository on each machine that ran a task on it lately.
// A key a machine has already is not queued again.
func (s *Service) Sweep(ctx context.Context) error {
	byRepo, err := s.recent(ctx)
	if err != nil {
		return err
	}
	return errors.Join(s.withdrawOld(ctx), s.queueAll(ctx, byRepo, time.Time{}, anyHead))
}

// Pushed queues the new key of a repository after a push to its default branch, as the webhook tells it.
func (s *Service) Pushed(repo domain.Repo, branch string) {
	s.background(func(ctx context.Context) error {
		byRepo, err := s.recent(ctx)
		if err != nil || len(byRepo[repo]) == 0 {
			return err
		}
		return s.queueAll(ctx, places{repo: byRepo[repo]}, time.Time{}, func(h domain.WarmHead) bool { return h.Branch == branch })
	})
}

type places map[domain.Repo][]domain.RunnerID

// placesSince are the repositories on machines where a task ran since then: those a warm row says were used, and those the
// tasks say, which covers a repository that had no setup line and so no row.
func (s *Service) placesSince(ctx context.Context, since time.Time) ([]domain.WarmPlace, error) {
	used, err := s.cfg.Store.WarmPlaces(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("recent warm places: %w", err)
	}
	ran, err := s.cfg.Store.TaskPlaces(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("recent task places: %w", err)
	}
	out := slices.Clone(used)
	for _, p := range ran {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// recent is the allowed repositories with the machines that ran a task on them within BuildWindow. With no repository
// list yet nothing is allowed, and the list says why.
func (s *Service) recent(ctx context.Context) (places, error) {
	since, err := s.placesSince(ctx, s.cfg.Clock.Now().Add(-BuildWindow))
	if err != nil {
		return nil, err
	}
	allowed, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil && !errors.Is(err, domain.ErrNoRepositoryList) {
		return nil, fmt.Errorf("allowed repositories: %w", err)
	}
	out := places{}
	for _, p := range since {
		if slices.Contains(allowed, p.Repo) {
			out[p.Repo] = append(out[p.Repo], p.Machine)
		}
	}
	return out, nil
}

// Joined queues the build of each repository that joined the allowed list on every machine linked when it is called, when
// the home gives it a setup line or patches. A machine that is offline builds it after its first task there.
func (s *Service) Joined(repos []domain.Repo) {
	if s.cfg.Machines == nil || len(repos) == 0 {
		return
	}
	ids, err := s.linked(s.ctx)
	if err != nil {
		s.cfg.Log.Warn("warm state", "err", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	on := places{}
	for _, repo := range repos {
		on[repo] = ids
	}
	s.background(func(ctx context.Context) error { return s.queueAll(ctx, on, time.Time{}, anyHead) })
}

func (s *Service) linked(ctx context.Context) ([]domain.RunnerID, error) {
	ms, err := s.linkedMachines(ctx)
	ids := make([]domain.RunnerID, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	return ids, err
}

func (s *Service) linkedMachines(ctx context.Context) ([]domain.Machine, error) {
	ms, err := s.cfg.Machines.Machines(ctx)
	if err != nil {
		return nil, fmt.Errorf("hosts: %w", err)
	}
	now := s.cfg.Clock.Now()
	return slices.DeleteFunc(ms, func(m domain.Machine) bool { return m.State(now) != domain.MachineLinked }), nil
}

func (s *Service) queue(ctx context.Context, repo domain.Repo, machines []domain.RunnerID, used time.Time) error {
	return s.queueAll(ctx, places{repo: machines}, used, anyHead)
}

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

// queueOn reads the key of the repository now and queues it on each machine, when the head passes when. A repository
// with no setup line and no patches gets no build, and its queued ones are dropped.
func (s *Service) queueOn(ctx context.Context, repo domain.Repo, machines []domain.RunnerID, used time.Time, when func(domain.WarmHead) bool) error {
	home, err := s.newestHome(ctx, repo)
	if err != nil {
		return err
	}
	if s.nothingToRun(home) {
		var errs []error
		for _, m := range machines {
			errs = append(errs, s.cfg.Store.DropQueuedWarm(ctx, repo, m))
		}
		return errors.Join(errs...)
	}
	head, in, err := s.currentInputs(ctx, repo, home)
	if err != nil {
		return err
	}
	if !when(head) {
		return nil
	}
	box, err := s.inputsOn(ctx, in)
	if err != nil {
		return err
	}
	row := domain.WarmRow{Repo: repo, Branch: head.Branch, Commit: head.Commit, HomeCommit: home.Commit, QueuedAt: s.cfg.Clock.Now(), UsedAt: used}
	var errs []error
	for _, m := range machines {
		on, known := box(m)
		if !known {
			s.cfg.Log.Info("no warm state: the host is revoked, or has not named its Box image and layout yet", "repo", repo, "machine", m)
			continue
		}
		row.Machine, row.Key, row.Box, row.Dir = m, on.Key(), on.Box, on.Dir
		errs = append(errs, s.queueRow(ctx, row))
	}
	return errors.Join(errs...)
}

// newestHome is what the home gives the repository at its newest commit, or in the copy held when that cannot be read.
func (s *Service) newestHome(ctx context.Context, repo domain.Repo) (HomeRepo, error) {
	var why error
	if s.cfg.NewestHome != nil {
		var commit domain.Commit
		if commit, why = s.cfg.NewestHome(ctx); why == nil {
			var home HomeRepo
			if home, why = s.cfg.Home.Repository(commit, repo); why == nil {
				return home, nil
			}
		}
	}
	home, err := s.cfg.Home.Repository("", repo)
	if err != nil {
		return HomeRepo{}, fmt.Errorf("the organisation's home for %s: %w", repo, err)
	}
	if why != nil {
		s.cfg.Log.Warn("newest organisation home not read, so the prepare uses the copy held", "repo", repo, "home", home.Commit.Short(), "err", why)
	}
	return home, nil
}

func (s *Service) queueRow(ctx context.Context, row domain.WarmRow) error {
	added, err := s.cfg.Store.QueueWarm(ctx, row)
	if added {
		s.cfg.Log.Info("warm build queued", "repo", row.Repo, "machine", row.Machine, "key", row.Key[:12], "commit", row.Commit.Short())
	}
	return err //nolint:wrapcheck // the store names the build
}

// currentInputs reads the repository's default branch head and joins it with what the home gives.
func (s *Service) currentInputs(ctx context.Context, repo domain.Repo, home HomeRepo) (domain.WarmHead, domain.WarmInputs, error) {
	head, err := s.cfg.Forge.DefaultHead(ctx, repo)
	if err != nil {
		return domain.WarmHead{}, domain.WarmInputs{}, fmt.Errorf("the default branch of %s: %w", repo, err)
	}
	return head, domain.WarmInputs{Repo: repo, Files: head.Files, Patches: home.Patches, Setup: home.Setup}, nil
}

// inputsOn gives a machine's inputs of in, false while its runner has not given the content of the image the portal
// names or linked to give its layout: the sweep that its telling starts queues it then. A revoked machine has none. Without Machines a machine builds in the newest layout.
func (s *Service) inputsOn(ctx context.Context, in domain.WarmInputs) (func(domain.RunnerID) (domain.WarmInputs, bool), error) {
	if s.cfg.Machines == nil {
		return func(domain.RunnerID) (domain.WarmInputs, bool) {
			return s.on(in, domain.Machine{Layout: domain.MachineLayoutPerRepo})
		}, nil
	}
	ms, err := s.cfg.Machines.Machines(ctx)
	if err != nil {
		return nil, fmt.Errorf("hosts: %w", err)
	}
	return func(id domain.RunnerID) (domain.WarmInputs, bool) {
		i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == id })
		if i < 0 || !ms[i].RevokedAt.IsZero() {
			return in, false
		}
		return s.on(in, ms[i])
	}, nil
}

// on is in as the machine builds it: its key names the Box image by what the machine's runner gave, and the tree its
// runner sets up in.
func (s *Service) on(in domain.WarmInputs, m domain.Machine) (domain.WarmInputs, bool) {
	var known bool
	in.Box, known = s.boxOf(m)
	l, laid := m.Layout.Layout()
	in.Dir = l.Dir(in.Repo)
	return in, known && laid
}

// boxOf is the content the machine's runner gave for the Box image named; without Machines or a name, the name.
func (s *Service) boxOf(m domain.Machine) (string, bool) {
	switch {
	case s.cfg.Machines == nil || s.cfg.BoxImage == "":
		return s.cfg.BoxImage, true
	case m.BoxImage != s.cfg.BoxImage || m.BoxContent == "":
		return "", false
	}
	return m.BoxContent, true
}

// Pick is the warm state a task of the repository starts from on the machine, and why none when it starts cold.
// Only a state built in the tree the task's layout gives counts. warmOK is false for a runner too old to start from
// one. A machine with no such row queues a build in the background, so the task never waits for it.
func (s *Service) Pick(ctx context.Context, repo domain.Repo, layout domain.Layout, machine domain.RunnerID, warmOK bool) domain.WarmPick {
	now := s.cfg.Clock.Now()
	if err := s.cfg.Store.UsedWarm(ctx, repo, machine, now); err != nil {
		s.cfg.Log.Warn("warm state use not recorded", "repo", repo, "machine", machine, "err", err)
	}
	if home, err := s.cfg.Home.Repository("", repo); err == nil && s.nothingToRun(home) {
		return domain.WarmPick{Cold: domain.ColdNoSetup}
	}
	rows, err := s.cfg.Store.WarmStates(ctx, repo, machine)
	if err != nil {
		return domain.WarmPick{Cold: "the warm states could not be read: " + err.Error()}
	}
	dir := layout.Dir(repo)
	rows = slices.DeleteFunc(rows, func(r domain.WarmRow) bool { return r.Dir != dir })
	p := domain.PickWarm(rows, warmOK, s.boxNow(ctx, machine))
	if warmOK && (len(rows) == 0 || p.Cold == domain.ColdOldBox) {
		s.background(func(ctx context.Context) error { return s.queue(ctx, repo, []domain.RunnerID{machine}, now) })
	}
	return p
}

// boxNow is the content of the machine's Box image now, empty when it is not known.
func (s *Service) boxNow(ctx context.Context, machine domain.RunnerID) string {
	on, err := s.inputsOn(ctx, domain.WarmInputs{})
	if err != nil {
		s.cfg.Log.Warn("warm state Box image not read", "machine", machine, "err", err)
		return ""
	}
	in, _ := on(machine)
	return in.Box
}

// Next is the build the machine runs now, with the setup line and patches of the home its key was read at. A build
// already building is given again, which the runner joins. With Prepare tasks on, a queued row waits for its task and only
// a build from before is given.
func (s *Service) Next(ctx context.Context, machine domain.RunnerID) (domain.WarmBuild, bool, error) {
	next := s.cfg.Store.NextWarm
	if s.prepares {
		next = s.building
	}
	row, ok, err := next(ctx, machine)
	if err != nil || !ok {
		return domain.WarmBuild{}, false, err //nolint:wrapcheck // the store names the machine
	}
	home, err := s.cfg.Home.Repository(row.HomeCommit, row.Repo)
	if err != nil {
		return domain.WarmBuild{}, false, fmt.Errorf("the organisation's home for the warm build of %s: %w", row.Repo, err)
	}
	return domain.WarmBuild{Row: row, Setup: home.Setup, Patches: home.Patches}, true, nil
}

func (s *Service) building(ctx context.Context, machine domain.RunnerID) (domain.WarmRow, bool, error) {
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	i := slices.IndexFunc(rows, func(w domain.WarmRow) bool { return w.Phase == domain.WarmBuilding })
	if err != nil || i < 0 {
		return domain.WarmRow{}, false, err //nolint:wrapcheck // the store names the machine
	}
	return rows[i], true, nil
}

// Done records how a build ended: the state the runner made, or the reason it failed. A failure keeps the last ready
// state for the tasks.
func (s *Service) Done(ctx context.Context, b domain.WarmBuild, got domain.WarmState, failure string) error {
	row := b.Row
	row.Output, row.EndedAt = domain.OutputTail(got.Output), s.cfg.Clock.Now()
	if failure != "" {
		row.Phase, row.Failure = domain.WarmFailed, failure
		row.Output = cmp.Or(row.Output, failure)
	} else {
		row.Phase, row.Image, row.Volume, row.Commit, row.BuiltAt, row.ImageBytes = domain.WarmReady, got.Image, got.Volume, domain.Commit(got.Commit), got.BuiltAt, got.ImageBytes
	}
	s.cfg.Log.Info("warm build ended", "repo", row.Repo, "machine", row.Machine, "key", row.Key[:min(12, len(row.Key))], "state", row.Phase, "failure", row.Failure)
	return s.cfg.Store.EndWarm(ctx, row) //nolint:wrapcheck // the store names the build
}

// Tidy drops the machine's rows that should go, and asks the machine to remove their objects through remove, which
// names the keys a Box still runs from. Such a row stays and is asked again on the next call. A repository's states
// go when it is off the allowed list, and when neither a task on the machine nor their save was within domain.WarmKeepUnused. An
// older ready state goes when a newer one of the same tree is ready. A building row stays. With nothing to remove, remove is asked only when sweep says so, so the
// machine can clear what a build that died left. A sweep also asks for the states of failed Prepare tasks, whose rows
// stay: one that ended between the save and the check left its state there.
func (s *Service) Tidy(ctx context.Context, machine domain.RunnerID, sweep bool, remove func(ctx context.Context, keys []string) (busy []string, err error)) error {
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	if err != nil {
		return fmt.Errorf("warm states of %s: %w", machine, err)
	}
	drop, err := s.removals(ctx, machine, rows)
	if err != nil {
		return err
	}
	keys := keysOf(drop, func(w domain.WarmRow) bool { return w.Phase == domain.WarmReady })
	if sweep {
		keys = append(keys, keysOf(rows, func(w domain.WarmRow) bool { return w.Task != "" && w.Phase == domain.WarmFailed })...)
	}
	var busy []string
	if len(keys) > 0 || sweep {
		if busy, err = remove(ctx, keys); err != nil {
			return fmt.Errorf("remove warm states on %s: %w", machine, err)
		}
	}
	return s.dropRows(ctx, drop, busy)
}

// Known names the key of each of the machine's warm rows, whatever its phase, so the machine can tell which of its warm
// objects have no row.
func (s *Service) Known(ctx context.Context, machine domain.RunnerID) ([]string, error) {
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	if err != nil {
		return nil, fmt.Errorf("warm states of %s: %w", machine, err)
	}
	return keysOf(rows, func(domain.WarmRow) bool { return true }), nil
}

// Forget drops the machine's row of the warm state key, as Tidy drops a removed one.
func (s *Service) Forget(ctx context.Context, machine domain.RunnerID, key string) error {
	rows, err := s.cfg.Store.MachineWarm(ctx, machine)
	if err != nil {
		return fmt.Errorf("warm states of %s: %w", machine, err)
	}
	return s.dropRows(ctx, slices.DeleteFunc(rows, func(w domain.WarmRow) bool { return w.Key != key }), nil)
}

func keysOf(rows []domain.WarmRow, want func(domain.WarmRow) bool) []string {
	var out []string
	for _, w := range rows {
		if want(w) {
			out = append(out, w.Key)
		}
	}
	return out
}

func (s *Service) dropRows(ctx context.Context, drop []domain.WarmRow, busy []string) error {
	var errs []error
	for _, w := range drop {
		if slices.Contains(busy, w.Key) {
			continue
		}
		errs = append(errs, s.cfg.Store.DropWarm(ctx, w.Repo, w.Machine, []string{w.Key}))
		if w.Phase == domain.WarmReady {
			s.cfg.Log.Info("warm state dropped", "repo", w.Repo, "machine", w.Machine, "key", w.Key[:min(12, len(w.Key))])
		}
	}
	return errors.Join(errs...)
}

// removals are the rows of the machine that should go now, none when the allowed list or the recent places cannot be read.
func (s *Service) removals(ctx context.Context, machine domain.RunnerID, rows []domain.WarmRow) ([]domain.WarmRow, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	allowed, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil {
		return nil, fmt.Errorf("allowed repositories: %w", err)
	}
	since := s.cfg.Clock.Now().Add(-domain.WarmKeepUnused)
	ran, err := s.placesSince(ctx, since)
	if err != nil {
		return nil, err
	}
	type tree struct {
		repo domain.Repo
		dir  string
	}
	byTree := map[tree][]domain.WarmRow{}
	for _, w := range rows {
		byTree[tree{w.Repo, w.Dir}] = append(byTree[tree{w.Repo, w.Dir}], w)
	}
	var out []domain.WarmRow
	for t, rs := range byTree {
		off := !slices.Contains(allowed, t.repo)
		used := slices.Contains(ran, domain.WarmPlace{Repo: t.repo, Machine: machine})
		out = append(out, repoRemovals(rs, func(w domain.WarmRow) bool { return off || !used && w.Ended().Before(since) })...)
	}
	return out, nil
}

// repoRemovals are the rows of one repository's tree on one machine that go: each idle one but a building one, and the
// ready states older than the one tasks start from. Each tree keeps its own, so tasks laid out the old way still start
// warm.
func repoRemovals(rows []domain.WarmRow, idle func(domain.WarmRow) bool) []domain.WarmRow {
	keep := domain.PickWarm(rows, true, "").Use
	var out []domain.WarmRow
	for _, w := range rows {
		older := w.Phase == domain.WarmReady && keep != nil && w.Key != keep.Key
		if !w.Phase.UnderWay() && (idle(w) || older) {
			out = append(out, w)
		}
	}
	return out
}
