package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// reconcile makes what the runner holds match what the store wants: a task the portal no longer
// wants is stopped, a task whose keep window ended is released, and a task still starting on this
// machine is started again. A cancel on any replica reaches the runner this way, on the holder's next tick.
// The tasks are read before the list, so a task that was running then had its containers up before the runner listed them.
func (h *holding) reconcile(ctx context.Context) error {
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return fmt.Errorf("tasks on the host: %w", err)
	}
	revived := h.revivedAt(ctx, on)
	var listed wire.TaskListReply
	if err := tickCall(ctx, h.link, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		return err
	}
	h.noteUsers(listed.Tasks)
	h.listed = listed.Tasks
	h.forgetSaves(listed.Tasks)
	held := slices.DeleteFunc(slices.Clone(listed.Tasks), func(lt wire.ListedTask) bool { return !domain.IsHeldBox(domain.TaskID(lt.Task)) })
	tasks := slices.DeleteFunc(slices.Clone(listed.Tasks), func(lt wire.ListedTask) bool { return domain.IsHeldBox(domain.TaskID(lt.Task)) })
	errs := []error{h.keepOrStop(ctx, tasks), h.keepHeld(ctx, held), h.settleHeld(ctx, held), h.stopLongestAsleep(ctx, tasks)}
	errs = append(errs, h.giveBoxesBack(ctx, tasks))
	for _, t := range on {
		if t.State == domain.Starting {
			h.launch(ctx, t)
		}
		if t.State.HasSession() {
			errs = append(errs, h.lost(ctx, t, listed.Tasks, revived))
		}
	}
	return errors.Join(errs...)
}

// lost revives a task with a session whose containers exited, as domain.Revive decides from the newest revive, read
// before the list, and fails one whose containers are gone or that cannot be revived, naming them. A revive the runner
// lists with no note, as a portal that died before its reply leaves, is noted first. Another launch is left alone.
func (h *holding) lost(ctx context.Context, t domain.Task, listed []wire.ListedTask, revived map[domain.TaskID]time.Time) error {
	i := slices.IndexFunc(listed, func(lt wire.ListedTask) bool { return lt.Task == string(t.ID) })
	if i < 0 {
		return h.fail(ctx, t, "the task's containers are gone from its host")
	}
	at, read := revived[t.ID]
	if listed[i].Run != t.Run || h.revives() && !read {
		return nil
	}
	if rv := listed[i].Revived; rv != nil && domain.RevivalUnnoted(at, rv.At) {
		h.inFlight(t.ID, func() { h.noteRevived(ctx, t, rv.Summary) })
		return nil
	}
	now := h.c.cfg.Clock.Now()
	switch r := domain.Revive(t, h.partsOf(listed[i].Parts, at, now), now, h.revives()); r.Step {
	case domain.ReviveFail:
		return h.fail(ctx, t, r.Reason)
	case domain.ReviveStart:
		h.revive(ctx, t)
	case domain.ReviveNothing:
	}
	return nil
}

func (h *holding) fail(ctx context.Context, t domain.Task, reason string) error {
	if _, err := h.c.cfg.Tasks.Report(ctx, t.ID, task.Report{Kind: task.PartLost, Run: t.Run, Text: reason}); err != nil && !errors.Is(err, domain.ErrRefused) {
		return fmt.Errorf("fail %s, %s: %w", t.ID, reason, err)
	}
	h.log.Info("failed a task whose containers are down", "task", t.ID, "reason", reason)
	return nil
}

// keepHeld stops each held Box the runner lists that has no row, and leaves the rest, whatever task works in them: a
// held Box has no keep window, and its key is no task to read.
func (h *holding) keepHeld(ctx context.Context, listed []wire.ListedTask) error {
	var errs []error
	for _, lt := range listed {
		_, err := h.heldBox(ctx, domain.TaskID(lt.Task))
		if !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		h.log.Info("stopping a held Box that has no row", "box", lt.Task)
		errs = append(errs, tickCall(ctx, h.link, wire.KindTaskStop, wire.TaskStop{Fence: lt.Fence}, nil))
	}
	return errors.Join(errs...)
}

func (h *holding) heldBox(ctx context.Context, key domain.TaskID) (domain.Box, error) {
	if h.c.cfg.Boxes == nil {
		return domain.Box{}, domain.ErrNotFound
	}
	b, err := h.c.cfg.Boxes.BoxByKey(ctx, key)
	if err != nil {
		return b, fmt.Errorf("held Box %s: %w", key, err)
	}
	return b, nil
}

// heldOn is the held Boxes on this host.
func (h *holding) heldOn(ctx context.Context) ([]domain.Box, error) {
	if h.c.cfg.Boxes == nil {
		return nil, nil
	}
	bs, err := h.c.cfg.Boxes.BoxesOn(ctx, h.id)
	if err != nil {
		return nil, fmt.Errorf("held Boxes on the host: %w", err)
	}
	return bs, nil
}

type held struct {
	lt wire.ListedTask
	t  domain.Task
	v  verdict
}

// keepOrStop decides what the runner does with each task it holds, from the stored tasks and the clock alone, so
// a restart of any replica loses no timer. A done or failed task keeps its containers until its keep window
// ends, then the runner is told to release them, after the event that says so is recorded: a release that did
// not reach the runner is sent again on the next tick and records nothing twice. A kept done task has its Box stopped.
// A machine keeps at most KeepEnded ended tasks: past that, those that ended earliest are released the same way.
func (h *holding) keepOrStop(ctx context.Context, listed []wire.ListedTask) error {
	var errs []error
	all := make([]held, 0, len(listed))
	for _, lt := range listed {
		hd, err := h.judge(ctx, lt)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		all = append(all, hd)
	}
	var kept []domain.Task
	for _, hd := range all {
		if hd.v == keep {
			kept = append(kept, hd.t)
		}
	}
	over := domain.OverKept(kept, h.c.cfg.KeepEnded)
	for _, hd := range all {
		if slices.Contains(over, hd.t.ID) {
			hd.v = overCap
		}
		errs = append(errs, h.act(ctx, hd))
	}
	return errors.Join(errs...)
}

func (h *holding) judge(ctx context.Context, lt wire.ListedTask) (held, error) {
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return held{}, fmt.Errorf("load task %s: %w", lt.Task, err)
	}
	v, verr := h.c.verdict(ctx, t, err == nil && t.Runner == h.id)
	return held{lt: lt, t: t, v: v}, verr
}

func (h *holding) act(ctx context.Context, hd held) error {
	f := hd.lt.Fence
	switch hd.v {
	case keep:
		h.stopRestarted(ctx, hd.t, hd.lt)
		if hd.t.BoxesSleep() {
			return h.sleepBox(ctx, hd.lt)
		}
		if hd.t.State.Live() {
			h.wakeBoxes(ctx, hd.t, pausedBoxes(hd.lt))
		}
		return nil
	case release:
		return h.release(ctx, hd.t, f, h.c.cfg.Tasks.Released, "releasing a task whose keep window ended")
	case overCap:
		record := func(ctx context.Context, id domain.TaskID) (task.Outcome, error) {
			return h.c.cfg.Tasks.ReleasedOverCap(ctx, id, h.c.cfg.KeepEnded)
		}
		return h.release(ctx, hd.t, f, record, "releasing an ended task past the host's cap")
	case stop:
		return h.stop(ctx, hd)
	}
	return nil
}

// stop removes a task's containers, and the lines of its Box when it is gone or ended here.
func (h *holding) stop(ctx context.Context, hd held) error {
	f := hd.lt.Fence
	if !h.mayGo(ctx, hd.t, f, hd.t.State == domain.Queued && hd.t.Runner == h.id) {
		return nil
	}
	if hd.t.ID == "" || hd.t.Runner == h.id && !hd.t.State.Live() {
		if err := h.boxLinesGone(ctx, domain.TaskID(f.Task)); err != nil {
			return err
		}
	}
	h.log.Info("stopping a task the portal no longer wants", "task", f.Task, "run", f.Run)
	return tickCall(ctx, h.link, wire.KindTaskStop, wire.TaskStop{Fence: f}, nil)
}

// Expire ends running tasks past their deadline or idle time on every tick, without a link, so an offline machine's tasks end too.
func (c *Control) Expire(ctx context.Context) {
	tick := time.NewTicker(c.cfg.Tick)
	defer tick.Stop()
	for {
		if err := c.expire(ctx); err != nil {
			c.cfg.Log.Warn("time limit", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *Control) expire(ctx context.Context) error {
	ms, err := c.cfg.Store.Machines(ctx)
	if err != nil {
		return fmt.Errorf("hosts: %w", err)
	}
	now := c.cfg.Clock.Now()
	var errs []error
	for _, m := range ms {
		errs = append(errs, c.expireOn(ctx, m.ID, now))
	}
	return errors.Join(errs...)
}

func (c *Control) expireOn(ctx context.Context, id domain.RunnerID, now time.Time) error {
	on, err := c.cfg.Store.TasksOn(ctx, id)
	if err != nil {
		return fmt.Errorf("tasks on %s: %w", id, err)
	}
	var errs []error
	for _, t := range on {
		if !t.Due(now) {
			continue
		}
		if _, err := c.cfg.Tasks.TimeLimit(ctx, t.ID); err != nil && !errors.Is(err, domain.ErrRefused) {
			errs = append(errs, fmt.Errorf("fail %s at its time limit: %w", t.ID, err))
		}
	}
	return errors.Join(errs...)
}

// release records why the task is released and, once its agent's session is saved, tells the runner to remove its
// containers. A record the task service refuses means a person reopened the task meanwhile, so nothing is removed.
func (h *holding) release(ctx context.Context, t domain.Task, f wire.Fence, record func(context.Context, domain.TaskID) (task.Outcome, error), why string) error {
	if _, err := record(ctx, t.ID); err != nil {
		if errors.Is(err, domain.ErrRefused) {
			return nil
		}
		return fmt.Errorf("record the release of %s: %w", f.Task, err)
	}
	if !h.mayGo(ctx, t, f, true) {
		return nil
	}
	if err := h.boxLinesGone(ctx, t.ID); err != nil {
		return err
	}
	h.log.Info(why, "task", f.Task, "run", f.Run)
	return tickCall(ctx, h.link, wire.KindTaskRelease, wire.TaskRelease{Task: f.Task}, nil)
}

// boxLinesGone deletes the own lines of the Box moor made for id as that Box goes for good: a task gone, or ended here
// and not queued again or moved away. A repeat finds none and deletes nothing.
func (h *holding) boxLinesGone(ctx context.Context, id domain.TaskID) error {
	if h.c.cfg.Boxes == nil {
		return nil
	}
	if err := h.c.cfg.Boxes.DeleteBoxSpec(ctx, id); err != nil {
		return fmt.Errorf("the lines of the Box of %s: %w", id, err)
	}
	return nil
}

// verdict is verdictOf with the newer-run question answered from the store, which only a finished task asks.
func (c *Control) verdict(ctx context.Context, t domain.Task, mine bool) (verdict, error) {
	newer := false
	if mine && t.Ended() {
		var err error
		if newer, err = c.cfg.Store.HasNewer(ctx, t); err != nil {
			return stop, fmt.Errorf("look for a newer run of %s: %w", t.ID, err)
		}
	}
	return verdictOf(t, mine, newer, c.cfg.Clock.Now()), nil
}

type verdict uint8

const (
	// keep leaves the task's containers alone.
	keep verdict = iota
	// release removes the containers of a done or failed task after its keep window.
	release
	// stop removes the containers of a task the portal has no more use for: one that is gone, on another
	// machine, cancelled or superseded.
	stop
	// overCap releases a kept ended task that ended before the most recent ones the machine keeps.
	overCap
)

// verdictOf is what the portal wants of the containers a machine holds for t. mine says t is on this machine, and
// newer says a newer task of the same work is past waiting, which cuts a finished task's keep window short.
// A task with no keep window to end is kept for as long as it is done or failed. A queued task has no containers of its
// own yet: any the machine holds are those of the run before a reopen, which go before it starts again from its prompt.
func verdictOf(t domain.Task, mine, newer bool, now time.Time) verdict {
	switch {
	case !mine, t.State == domain.Queued:
		return stop
	case t.State.Live():
		return keep
	case t.Kept(now, newer):
		return keep
	case t.Ended():
		return release
	}
	return stop
}

// watch follows task.watch for the life of the link, opening it again after a drop.
func (h *holding) watch(ctx context.Context) {
	b := backoff.NewExponentialBackOff()
	b.MaxInterval = 5 * time.Second
	_, _ = backoff.Retry(ctx, func() (struct{}, error) {
		err := h.follow(ctx)
		select {
		case <-h.link.Done():
			return struct{}{}, backoff.Permanent(err)
		default:
		}
		return struct{}{}, err
	}, backoff.WithBackOff(b), backoff.WithMaxElapsedTime(0))
}

func (h *holding) follow(ctx context.Context) error {
	st, err := h.link.Open(ctx, wire.KindTaskWatch, wire.TaskWatch{}, nil)
	if err != nil {
		return fmt.Errorf("open task.watch: %w", err)
	}
	defer func() { _ = st.Close() }()
	for {
		var l wire.TaskWatchLine
		if err := st.Recv(&l); err != nil {
			return fmt.Errorf("task.watch: %w", err)
		}
		h.line(ctx, l)
	}
}

// line turns a session line into a report, and the state machine decides what it moves. A live
// session means the desk, Box and proxy are up; a finished one means the harness exited, a working one
// that the agent is on a turn, and a done, idle or error one that the agent's turn ended. A blocked one shows the screen of an
// agent that waits for a person until a line in any other state clears it.
// blockedScreen is what a session line says of an agent that waits for a person: the screen's last lines, a stand-in
// when they could not be read, or nothing for an agent that is not blocked.
func blockedScreen(l wire.TaskWatchLine) string {
	switch {
	case l.State != wire.SessionBlocked:
		return ""
	case l.Text == "":
		return "(the screen could not be read)"
	}
	return l.Text
}

// transcript records the rows of a line from the harness's log. A task that took none is only logged, since the next
// read of the log does not send them again but a watch that opens does.
func (h *holding) transcript(ctx context.Context, l wire.TaskWatchLine) {
	if l.Transcript == nil || h.c.cfg.Transcript == nil {
		return
	}
	rows := make([]domain.TranscriptRow, len(l.Transcript.Items))
	for i, it := range l.Transcript.Items {
		rows[i] = domain.TranscriptRow{Kind: domain.EventKind(it.Kind), Data: it.Data}
	}
	if err := h.c.cfg.Transcript(ctx, domain.TaskID(l.Task), rows); err != nil {
		h.log.Warn("record the session log", "task", l.Task, "err", err)
	}
}

// heldNote keeps a note of a held Box on the Box's row, as no task's rows take it.
func (h *holding) heldNote(ctx context.Context, l wire.TaskWatchLine) {
	phase, detail := domain.NotePhase(l.Text)
	if h.c.cfg.Boxes == nil || !slices.Contains(domain.BoxNotes, phase) {
		return
	}
	n := domain.BoxNote{Detail: detail, At: l.At}
	if n.At.IsZero() {
		n.At = h.c.cfg.Clock.Now()
	}
	if err := h.c.cfg.Boxes.NoteHeldBox(ctx, domain.TaskID(l.Task), h.id, phase, n); err != nil && !errors.Is(err, domain.ErrNotFound) {
		h.log.Warn("keep a note of a held Box", "box", l.Task, "err", err)
	}
}

func (h *holding) line(ctx context.Context, l wire.TaskWatchLine) {
	if l.Usage != nil && h.c.cfg.Usage != nil {
		u := domain.Usage{Steps: l.Usage.Steps, Tokens: l.Usage.Tokens, Model: l.Usage.Model}
		if err := h.c.cfg.Usage(ctx, domain.TaskID(l.Task), u); err != nil {
			h.log.Warn("keep usage", "task", l.Task, "err", err)
		}
	}
	switch {
	case l.Part == wire.TranscriptPart:
		h.transcript(ctx, l)
	case l.Part == wire.ExecPart && domain.IsHeldBox(domain.TaskID(l.Task)):
		h.heldCommand(ctx, l)
	case l.Part == wire.ExecPart:
		h.command(ctx, l)
	case l.Part == wire.NotePart && domain.IsHeldBox(domain.TaskID(l.Task)):
		h.heldNote(ctx, l)
	case l.Part == wire.NotePart:
		h.report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.Noted, Run: l.Run, Text: l.Text})
	case l.Part == wire.SessionPart && l.State == wire.SessionFinished:
		h.report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.HarnessExited, Run: l.Run, Text: l.Text})
	case l.Part == wire.SessionPart:
		h.sessionUp(ctx, l)
		h.report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.Blocked, Run: l.Run, Text: blockedScreen(l)})
		switch {
		case l.State == wire.SessionWorking:
			h.report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.Working, Run: l.Run, Turn: l.Turn})
		case l.TurnEnded():
			h.report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.TurnEnded, Run: l.Run, Turn: l.Turn, Text: l.Text})
		}
		h.heardSession(l)
	}
}
