package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// place offers waiting tasks, oldest first, to a machine that takes new tasks and has free slots. A machine whose
// update is out takes none, as its runner refuses starts until it restarts.
// The claim is the task service's slot-taken report: its write checks the task's version under a row
// lock, so when two replicas claim one task the state machine refuses the second.
func (h *holding) place(ctx context.Context) error {
	m, err := h.c.cfg.Store.Machine(ctx, h.id)
	if err != nil {
		return fmt.Errorf("read machine: %w", err)
	}
	free := freeSlots(h.slots, m, h.namedBoxes)
	if !m.DrainingSince.IsZero() || !m.RevokedAt.IsZero() || m.Update.State == domain.UpdateUpdating || free <= 0 {
		return nil
	}
	ids, err := h.startable(ctx, free)
	if err != nil {
		return err
	}
	if len(ids) > 0 && h.shortOfMemory(ctx) {
		h.noteShort(ctx, ids)
		return nil
	}
	for _, id := range ids {
		out, err := h.c.cfg.Tasks.Report(ctx, id, task.Report{Kind: task.SlotTaken, Runner: h.id})
		if err != nil || len(out.Events) == 0 {
			h.log.Debug("not claimed", "task", id, "err", err)
			continue
		}
		h.launch(ctx, out.Task)
	}
	return nil
}

// startable is up to free waiting tasks, oldest first, that this machine's runner can start. One whose start record keeps
// trees the runner cannot lay out is noted and left queued for a newer runner, and the tasks after it are offered.
func (h *holding) startable(ctx context.Context, free int) ([]domain.TaskID, error) {
	passed := map[domain.TaskID]bool{}
	for {
		limit := free + len(passed)
		ids, err := h.c.cfg.Store.WaitingTasks(ctx, limit)
		if err != nil {
			return nil, fmt.Errorf("waiting tasks: %w", err)
		}
		var out []domain.TaskID
		more := false
		for _, id := range ids {
			switch {
			case passed[id]:
			case h.passes(ctx, id):
				passed[id], more = true, true
			default:
				out = append(out, id)
			}
		}
		if !more || len(ids) < limit {
			return out[:min(len(out), free)], nil
		}
	}
}

// passes tells whether this machine leaves the task for another, noting why on it. A task that cannot be read is offered.
func (h *holding) passes(ctx context.Context, id domain.TaskID) bool {
	t, err := h.c.cfg.Store.Load(ctx, id)
	if err != nil || !h.cannotLayOut(t.Layout()) {
		return false
	}
	text := domain.NoteText(domain.PhaseQueuedForRunner, fmt.Sprintf("%s's runner speaks protocol %d; this task keeps a work tree per repository, which needs %d", h.id, h.proto, wire.ProtoPrefetch))
	h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	return true
}

// cannotLayOut is true for a layout this machine's runner cannot lay the work trees out in.
func (h *holding) cannotLayOut(l domain.Layout) bool {
	return l == domain.LayoutPerRepo && h.proto < wire.ProtoPrefetch
}

// memoryFloor is the least available memory a host takes a new task with. engine-03 had 2 GiB available when two
// agent sessions dropped, and a PR-evidence task's app stack and browser take about this much.
const memoryFloor = 4 << 30

// shortOfMemory tells whether the runner's host has less than memoryFloor available. A runner before runner.report is
// asked no more on this link, and one whose report fails takes the task, as a machine did before the floor.
func (h *holding) shortOfMemory(ctx context.Context) bool {
	if h.noReport.Load() {
		return false
	}
	var rep wire.RunnerReportReply
	err := tickCall(ctx, h.link, wire.KindRunnerReport, wire.RunnerReport{}, &rep)
	switch {
	case errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}):
		h.noReport.Store(true)
		return false
	case err != nil:
		h.log.Warn("memory not read, placing as before", "err", err)
		return false
	}
	return rep.MemAvailable < memoryFloor
}

// noteShort notes on each task this machine would have taken that its host is short of memory. The note reads the
// same on every tick, so a task gets it once.
func (h *holding) noteShort(ctx context.Context, ids []domain.TaskID) {
	text := domain.NoteText(domain.PhaseLowMemory, string(h.id)+" has under "+strconv.Itoa(memoryFloor>>30)+" GiB available")
	for _, id := range ids {
		t, err := h.c.cfg.Store.Load(ctx, id)
		if err != nil {
			h.log.Warn("low memory not noted", "task", id, "err", err)
			continue
		}
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	}
}

// freeSlots is the one count of free slots, for a task and a Box alike: each starting, running or delivering task holds
// one, a kept done task none, and each running Box other than a task's main one holds one more.
func freeSlots(slots int, m domain.Machine, extra int) int { return slots - m.Running - extra }

// launch starts the task on the runner unless a start of it is already in flight from this link.
func (h *holding) launch(ctx context.Context, t domain.Task) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.starting[t.ID] {
		return
	}
	h.starting[t.ID] = true
	h.wg.Go(func() {
		h.start(ctx, t)
		h.mu.Lock()
		delete(h.starting, t.ID)
		h.mu.Unlock()
	})
}

// start sends task.start and reports what the runner answered. A start the runner refused or failed
// is a part that did not start. One cut short by the link, or one a runner about to update answered busy, is left as it
// is: the task stays starting and the next tick sends the same fence again, which the runner joins.
// The task is read again first, as a tick's snapshot can predate the end of the start before it.
func (h *holding) start(ctx context.Context, t domain.Task) {
	t, ok := h.stillStarting(ctx, t)
	if !ok {
		return
	}
	var err error
	if t.Lock, err = h.recordOf(ctx, t); !h.admitted(ctx, t, err) {
		return
	}
	s := h.startOf(ctx, t)
	settings := h.settingsVersion(ctx, t)
	if h.lazy() {
		if !h.admitted(ctx, t, h.admit(ctx, t)) {
			return
		}
		s.LazyBox = true
		s.Prefetch, s.Repos = prefetchOf(t)
	} else {
		// A runner before lazy Boxes refuses the field and makes the Box with the task, so the start carries its spec.
		if !h.withBoxSpec(ctx, t, &s) {
			return
		}
	}
	var on wire.TaskStartReply
	err = call(ctx, h.link, wire.KindTaskStart, s, &on)
	var we *wire.Error
	switch {
	case err == nil:
		h.fillLock(ctx, t, on)
		h.started(ctx, t, settings)
	case errors.As(err, &we) && we.Code == wire.CodeBusy:
		h.log.Info("start held back", "task", t.ID, "reason", we.Msg)
	case errors.As(err, &we) && we.Code != wire.CodeCancelled:
		h.report(ctx, t.ID, task.Report{Kind: task.PartFailed, Run: t.Run, Text: we.Msg})
	default:
		h.log.Info("start cut short", "task", t.ID, "err", err)
	}
}

// recordOf is the task's start record, refused when it keeps a tree per repository and this runner cannot lay one out.
func (h *holding) recordOf(ctx context.Context, t domain.Task) (*domain.Lock, error) {
	l, err := h.lockOf(ctx, t)
	if err == nil && l != nil && h.cannotLayOut(l.Layout) {
		return nil, &RefusedStart{Reason: fmt.Sprintf("this task keeps a work tree per repository, which machine %s's runner, of protocol %d, cannot lay out; it needs %d", h.id, h.proto, wire.ProtoPrefetch)}
	}
	return l, err
}

// prefetchOf is whether t starts by prefetch, and the repositories it brings in, each at its recorded commit.
func prefetchOf(t domain.Task) (bool, []wire.RepoStart) {
	if t.Layout() != domain.LayoutPerRepo {
		return false, nil
	}
	repos := []wire.RepoStart{}
	for _, r := range t.Prefetched() {
		rs := wire.RepoStart{Repo: wire.Repo{Host: string(r.Host), Path: string(r.Path)}, Commit: string(t.Lock.CommitOf(r))}
		if r == t.Repo {
			rs.Ref = t.Ref
		}
		repos = append(repos, rs)
	}
	return true, repos
}

// fillLock records in the task's lock what the runner says the start ran on. A runner before the reply says nothing.
func (h *holding) fillLock(ctx context.Context, t domain.Task, on wire.TaskStartReply) {
	if h.c.cfg.FillLock == nil || t.Lock == nil {
		return
	}
	commits := []domain.LockRepo{{Repo: t.Repo.String(), Commit: domain.Commit(on.Commit)}}
	if on.Prefetched != nil {
		commits = commits[:0]
		for _, c := range on.Prefetched.Commits {
			commits = append(commits, domain.LockRepo{Repo: c.Repo.Host + "/" + c.Repo.Path, Commit: domain.Commit(c.Commit)})
		}
	}
	s := domain.Started{Commits: commits, BoxImage: on.BoxImage, Harness: on.Harness}
	if err := h.c.cfg.FillLock(ctx, t.ID, s); err != nil {
		h.log.Warn("lock not filled", "task", t.ID, "err", err)
	}
}

// started reports a start the runner took: the settings version it ran under, then the parts up.
func (h *holding) started(ctx context.Context, t domain.Task, settings int) {
	if settings > 0 {
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseSettings, "v"+strconv.Itoa(settings))})
	}
	h.report(ctx, t.ID, task.Report{Kind: task.PartsUp, Run: t.Run, Text: h.upText()})
}

// admitted reports a start refused with its reason, holds back one whose check failed otherwise, and tells whether the
// start goes on.
func (h *holding) admitted(ctx context.Context, t domain.Task, err error) bool {
	var refused *RefusedStart
	switch {
	case errors.As(err, &refused):
		h.report(ctx, t.ID, task.Report{Kind: task.PartFailed, Run: t.Run, Text: refused.Reason})
		return false
	case err != nil:
		h.log.Warn("start not checked, held back", "task", t.ID, "err", err)
		return false
	}
	return true
}

// admit checks a start that makes no Box.
func (h *holding) admit(ctx context.Context, t domain.Task) error {
	if h.c.cfg.Admit == nil {
		return nil
	}
	return h.c.cfg.Admit(ctx, t)
}

// upText says which parts a start brought up. A lazy start makes no Box, so a task that says one is up would be wrong.
func (h *holding) upText() string {
	if h.lazy() {
		return "desk and proxy up"
	}
	return "desk, box and proxy up"
}

// settingsVersion is the newest settings version a start runs under, 0 when none was saved or no Settings is wired.
// A failed read leaves the task without the note rather than holding its start back.
func (h *holding) settingsVersion(ctx context.Context, t domain.Task) int {
	if h.c.cfg.Settings == nil {
		return 0
	}
	v, err := h.c.cfg.Settings(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			h.log.Warn("settings version not read", "task", t.ID, "err", err)
		}
		return 0
	}
	return v.N
}

// layoutFor is the layout a task first started on this runner records: a tree per repository on a runner that
// prefetches.
func (h *holding) layoutFor() domain.Layout {
	if h.proto >= wire.ProtoPrefetch {
		return domain.LayoutPerRepo
	}
	return domain.LayoutRoot
}

// lazy tells whether the runner starts a task with no Box and makes it on box.start.
func (h *holding) lazy() bool { return h.proto >= wire.ProtoLazyBox }

// startOf is the task's start with this portal's images and the desk's environment.
func (h *holding) startOf(ctx context.Context, t domain.Task) wire.TaskStart {
	s := startOf(t, h.c.cfg.Access(t))
	s.Images = h.images(t.Lock)
	if h.c.cfg.DeskEnv != nil {
		s.DeskEnv = h.c.cfg.DeskEnv(ctx, t)
	}
	return s
}

// images are the task's locked images, or this portal's for a task with no lock.
func (h *holding) images(l *domain.Lock) *wire.Images {
	im := h.c.cfg.Images
	if l != nil && l.Images != (domain.LockImages{}) {
		im = wire.Images{Box: l.Images.Box, Desk: l.Images.Desk, Relay: l.Images.Relay, Proxy: l.Images.Proxy}
	}
	if h.proto >= wire.ProtoImages && im != (wire.Images{}) {
		return &im
	}
	return nil
}

// lockRepos is the repositories a new lock of t names: the one it was started on, at its commit, then the others it
// reaches, whose commits the portal fills.
func lockRepos(t domain.Task) []domain.LockRepo {
	out := []domain.LockRepo{{Repo: t.Repo.String(), Commit: t.Commit}}
	for _, r := range t.Repos {
		if r.Repo != t.Repo {
			out = append(out, domain.LockRepo{Repo: r.Repo.String()})
		}
	}
	return out
}

// lockOf is the task's lock, made now from what this start uses when the task has none yet.
func (h *holding) lockOf(ctx context.Context, t domain.Task) (*domain.Lock, error) {
	if h.c.cfg.Lock == nil || t.Lock != nil {
		return t.Lock, nil
	}
	im := h.c.cfg.Images
	l := domain.Lock{
		Repos: lockRepos(t), Layout: h.layoutFor(), Home: t.HomeCommit, Runner: h.peer.Build, Contract: im.Desk, Experiments: t.Experiments,
		Images: domain.LockImages{Box: im.Box, Desk: im.Desk, Relay: im.Relay, Proxy: im.Proxy},
		Unknown: map[string]string{
			"box_image": "the runner has not said yet",
			"harness":   "the runner has not said yet",
			"model":     "read from the harness's transcript when the agent's first turn ends; a harness with no reader never says",
		},
	}
	if t.Commit == "" {
		l.Unknown[domain.CommitKey(t.Repo.String())] = "the default branch tip, which the runner has not said yet"
	}
	if im == (wire.Images{}) {
		l.Unknown["images"] = "the runner's own image flags, which the link does not report"
	}
	if h.c.cfg.Settings != nil {
		if v, err := h.c.cfg.Settings(ctx); err == nil {
			l.Settings = "v" + strconv.Itoa(v.N) + " " + domain.TextSum(v.Text)
		}
	}
	if h.c.cfg.RepoSpec != nil {
		if v, err := h.c.cfg.RepoSpec(ctx, t.Repo); err == nil {
			l.RepoSpec = "v" + strconv.Itoa(v.N) + " " + domain.TextSum(v.Text)
		}
	}
	return h.keepLock(ctx, t, l)
}

// keepLock keeps l, first giving a tree to each repository the task can read when l keeps a tree per repository. The run
// repository gets one even with no read granted when the forge serves it with no credentials.
func (h *holding) keepLock(ctx context.Context, t domain.Task, l domain.Lock) (*domain.Lock, error) {
	if l.Layout == domain.LayoutPerRepo && h.c.cfg.Readable != nil {
		readable, err := h.c.cfg.Readable(ctx, t)
		if err != nil {
			return nil, fmt.Errorf("the repositories task %s can read: %w", t.ID, err)
		}
		for i, r := range l.Repos {
			l.Repos[i].Tree = slices.ContainsFunc(readable, func(x domain.Repo) bool { return x.String() == r.Repo })
			if r.Repo == t.Repo.String() && !l.Repos[i].Tree {
				l.Repos[i].Tree = h.public(ctx, t.Repo)
			}
		}
	}
	return h.c.cfg.Lock(ctx, t, l)
}

// public tells whether the forge serves repo to a fetch with no credentials. The portal asks the forge itself, not
// through the task's proxy, so a private answer reports no refusal on the task. A failed ask gives no tree.
func (h *holding) public(ctx context.Context, repo domain.Repo) bool {
	if h.c.cfg.Public == nil {
		return false
	}
	ok, err := h.c.cfg.Public(ctx, repo)
	if err != nil {
		h.log.Warn("the forge was not asked whether it serves the run repository with no token", "repo", repo, "err", err)
	}
	return ok && err == nil
}

// withBoxSpec puts the Box's spec into a start that makes the Box with the task, false when the start does not go on.
func (h *holding) withBoxSpec(ctx context.Context, t domain.Task, s *wire.TaskStart) bool {
	line, err := h.setupLine(ctx, t)
	if !h.admitted(ctx, t, err) {
		return false
	}
	spec := h.boxSpec(ctx, t, line)
	s.Setup, s.Warm, s.BoxEnv = spec.Setup, spec.Warm, spec.BoxEnv
	s.EtcHosts, err = h.etcHosts(ctx, t)
	return h.admitted(ctx, t, err)
}

// etcHosts is the names the task's locked repo spec gives its Box, empty when no EtcHosts is wired.
func (h *holding) etcHosts(ctx context.Context, t domain.Task) ([]wire.EtcHost, error) {
	if h.c.cfg.EtcHosts == nil {
		return nil, nil
	}
	hosts, err := h.c.cfg.EtcHosts(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("etc hosts of task %s: %w", t.ID, err)
	}
	out := make([]wire.EtcHost, len(hosts))
	for i, e := range hosts {
		out[i] = wire.EtcHost{Name: string(e.Name), Addr: e.Addr}
	}
	return out, nil
}

// setupLine is the repository's setup line, empty when it has none. A *RefusedStart is returned as is.
func (h *holding) setupLine(ctx context.Context, t domain.Task) (string, error) {
	if h.c.cfg.Setup == nil {
		return "", nil
	}
	return h.c.cfg.Setup(ctx, t)
}

// boxSpec is what the task's Box is made from: its setup line, the warm state picked for it, which a note names, and
// the settings' Box variables.
func (h *holding) boxSpec(ctx context.Context, t domain.Task, setup string) wire.BoxSpec {
	s := h.freshSpec(ctx, t)
	s.Setup, s.Warm = setup, h.pickWarm(ctx, t)
	return s
}

// freshSpec is what a fresh Box is made from: the task's checkout and the settings' Box variables, no setup or warm
// state. A task with a tree per repository checks out in a Box only its run repository's, at its recorded commit, and
// none when it has no read of it.
func (h *holding) freshSpec(ctx context.Context, t domain.Task) wire.BoxSpec {
	s := wire.BoxSpec{
		Repo: wire.Repo{Host: string(t.Repo.Host), Path: string(t.Repo.Path)}, Ref: t.Ref, Commit: string(t.Commit),
		Proxies: h.c.cfg.Access(t), Images: h.images(t.Lock),
	}
	if t.Layout() == domain.LayoutPerRepo {
		s.Repo, s.Ref, s.Commit, s.Dir = wire.Repo{}, "", "", t.BoxDir()
		if s.Dir != "" {
			s.Repo, s.Ref, s.Commit = wire.Repo{Host: string(t.Repo.Host), Path: string(t.Repo.Path)}, t.Ref, string(t.Lock.CommitOf(t.Repo))
		}
	}
	if h.c.cfg.BoxEnv != nil {
		s.BoxEnv = h.c.cfg.BoxEnv(ctx, t)
	}
	return s
}

// stillStarting reads the task again and says whether this runner still holds its start of the same run.
func (h *holding) stillStarting(ctx context.Context, t domain.Task) (domain.Task, bool) {
	cur, err := h.c.cfg.Store.Load(ctx, t.ID)
	switch {
	case err != nil:
		h.log.Warn("start held back to the next tick: task not read", "task", t.ID, "err", err)
		return cur, false
	case cur.State != domain.Starting || cur.Run != t.Run || cur.Runner != h.id:
		h.log.Info("start not sent: the task is no longer starting here", "task", t.ID, "state", cur.State, "run", cur.Run, "runner", cur.Runner)
		return cur, false
	}
	return cur, true
}

// pickWarm names the newest ready warm state of the task's repository on this machine, and notes which it is or why
// the Box starts cold. A task never waits for a warm build.
func (h *holding) pickWarm(ctx context.Context, t domain.Task) *wire.WarmState {
	w := h.c.cfg.Warm
	if w == nil {
		return nil
	}
	p := w.Pick(ctx, t.Repo, h.id, h.proto >= wire.ProtoWarm)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseWarm, p.Line(h.c.cfg.Clock.Now()))})
	if u := p.Use; u != nil {
		st := u.State()
		return &wire.WarmState{Key: st.Key, Image: st.Image, Volume: st.Volume, BuiltAt: st.BuiltAt, Commit: st.Commit}
	}
	return nil
}

func fenceOf(t domain.Task) wire.Fence { return wire.Fence{Task: string(t.ID), Run: t.Run, Gen: t.Gen} }

func startOf(t domain.Task, access wire.ProxyAccess) wire.TaskStart {
	s := wire.TaskStart{
		Fence: fenceOf(t), Repo: wire.Repo{Host: string(t.Repo.Host), Path: string(t.Repo.Path)},
		Ref: t.Ref, Commit: string(t.Commit), Prompt: t.Prompt, ReviewPrompt: t.ReviewPrompt, Harness: t.Harness, Proxies: access,
	}
	if t.Spec != nil {
		s.Spec = &wire.Spec{Name: string(t.Spec.Name), File: t.Spec.File}
	}
	if t.Event != nil {
		s.Event = &wire.Event{Source: string(t.Event.Source), Group: string(t.Event.Group), Rev: string(t.Event.Rev), Context: t.Event.Context}
	}
	return s
}

// report records a runner report. One the state machine finds stale or already past is expected
// when a line repeats or arrives late, so only other failures are logged.
func (h *holding) report(ctx context.Context, id domain.TaskID, r task.Report) {
	r.Runner = h.id
	_, err := h.c.cfg.Tasks.Report(ctx, id, r)
	if err != nil && !errors.Is(err, task.ErrStaleReport) && !errors.Is(err, domain.ErrRefused) && !errors.Is(err, domain.ErrNotFound) {
		h.log.Warn("report", "task", id, "err", err)
	}
}
