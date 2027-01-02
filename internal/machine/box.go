package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// boxKey is one Box of one task. The key with no name is the task's own: a start of a new Box holds it while it counts
// the task's Boxes and writes the row that takes the name, so two new Boxes never both take the last place.
type boxKey struct {
	task domain.TaskID
	name domain.BoxName
}

// boxOps tells whether the runner stops and starts Boxes. One that does not leaves a done task's Box running.
func (h *holding) boxOps() bool { return h.proto >= wire.ProtoBox && !h.noBox.Load() }

func (h *holding) boxLock(k boxKey) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.boxes == nil {
		h.boxes = map[boxKey]*sync.Mutex{}
	}
	m := h.boxes[k]
	if m == nil {
		m = &sync.Mutex{}
		h.boxes[k] = m
	}
	return m
}

func runningBoxes(lt wire.ListedTask) []domain.BoxName { return boxesIn(lt, "running") }

func pausedBoxes(lt wire.ListedTask) []domain.BoxName { return boxesIn(lt, "paused") }

func boxesIn(lt wire.ListedTask, state string) []domain.BoxName {
	var out []domain.BoxName
	for _, p := range lt.Parts {
		if n, ok := domain.BoxOfPart(p.Name); ok && p.State == state {
			out = append(out, n)
		}
	}
	return out
}

// stopBox stops the running Boxes of a task that gives up its slot, on a runner that cannot put them to sleep.
func (h *holding) stopBox(ctx context.Context, lt wire.ListedTask) error {
	return h.stopBoxes(ctx, lt, runningBoxes(lt))
}

// stopBoxes stops the Boxes names of a task the runner lists once, read again under their locks, it still gives up its
// slot: a steer may have reopened it, or a message given it its slot back.
func (h *holding) stopBoxes(ctx context.Context, lt wire.ListedTask, names []domain.BoxName) error {
	if !h.boxOps() || len(names) == 0 {
		return nil
	}
	unlock, ok := h.tryBoxLocks(domain.TaskID(lt.Task), names)
	if !ok {
		return nil
	}
	defer unlock()
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	if err != nil || !t.BoxesSleep() || t.Run != lt.Run {
		return nil //nolint:nilerr // the next tick reads it again
	}
	return h.sendBoxStop(ctx, t, names)
}

// tryBoxLocks takes the lock of each Box names of task id, or none when one is taken, and gives what lets them go.
func (h *holding) tryBoxLocks(id domain.TaskID, names []domain.BoxName) (func(), bool) {
	var held []*sync.Mutex
	unlock := func() {
		for _, m := range held {
			m.Unlock()
		}
	}
	for _, n := range names {
		m := h.boxLock(boxKey{id, n})
		if !m.TryLock() {
			unlock()
			return nil, false
		}
		held = append(held, m)
	}
	return unlock, true
}

func (h *holding) sendBoxStop(ctx context.Context, t domain.Task, names []domain.BoxName) error {
	err := tickCall(ctx, h.link, wire.KindBoxStop, wire.BoxStop{Fence: fenceOf(t)}, nil)
	if errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
		h.noBox.Store(true)
		h.log.Info("the runner does not stop Boxes, done tasks keep theirs running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("stop the Boxes of %s: %w", t.ID, err)
	}
	h.boxNote(ctx, t, domain.PhaseBoxStopped)
	for _, n := range names {
		h.boxMoved(ctx, t, n, domain.BoxStopped, "")
	}
	h.log.Info("stopped the Boxes of a task that holds no slot", "task", t.ID, "run", t.Run, "boxes", len(names))
	return nil
}

func (h *holding) boxNote(ctx context.Context, t domain.Task, phase string) {
	at := h.c.cfg.Clock.Now().UTC().Format(time.RFC3339Nano)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(phase, at)})
}

func (h *holding) boxMoved(ctx context.Context, t domain.Task, name domain.BoxName, s domain.BoxState, why string) {
	h.boxMovedFresh(ctx, t, name, s, why, false)
}

func (h *holding) boxMovedFresh(ctx context.Context, t domain.Task, name domain.BoxName, s domain.BoxState, why string, fresh bool) {
	h.report(ctx, t.ID, task.Report{Kind: task.BoxMoved, Run: t.Run, Box: s, BoxName: name, Text: why, Fresh: fresh})
}

// BoxResult is what asking for a task's Box came to, as the desk is told it.
type BoxResult = wire.BoxResult

const (
	BoxStartedNow  = wire.BoxStarted
	BoxWasRunning  = wire.BoxRunning
	BoxStartFailed = wire.BoxFailed
)

// reachOf is the ssh target of a Box: each answers to its name on the task's inner network, which the desk is on.
func reachOf(n domain.BoxName) string { return "rootless@" + string(n) }

// BoxOutcome answers the command that asked for the Box. Restarted says the Box had run before in this task, so
// processes started in it are gone. SetupFailed is the tail of a setup line that failed in a Box that runs, told only
// on the start that first brought the Box up: the run page keeps it, and a restart does not repeat it. PutBack names the
// saved files put back before setup, told with it. StateFailed is why a Prepare task's state is not offered, told on
// every start but the one whose SetupFailed says it. Reach is the ssh target the desk runs the Box's commands on, and Tree the work tree there.
type BoxOutcome struct {
	Result      BoxResult
	Reason      string
	Restarted   bool
	SetupFailed string
	PutBack     string
	StateFailed string
	Reach       string
	Tree        string
	// Setup is how the setup of the Box's current run went, told on every start while it runs: the start that ran it
	// may have ended with nobody waiting, or its answer gone to a caller that had left.
	Setup    *wire.BoxSetup
	setupRan bool
}

// holder is the link of a running task's machine, which this replica must hold for the task's Boxes to be asked of.
func (c *Control) holder(ctx context.Context, id domain.TaskID) (*holding, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if !t.State.HasSession() {
		return nil, fmt.Errorf("box of %s: the task is %s: %w", id, t.State, domain.ErrNoSession)
	}
	if err := c.slotGivenUp(ctx, t); err != nil {
		return nil, fmt.Errorf("box of %s: %w", id, err)
	}
	h, ok := c.held(t.Runner)
	if !ok {
		return nil, fmt.Errorf("box of %s: the link moved off this replica: %w", id, domain.ErrLinkMoving)
	}
	return h, nil
}

// startBox sends box.start under the Box's lock, so no tick stops the Box meanwhile, and records how it went.
func (h *holding) startBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	t, l, err := h.launchHere(ctx, id)
	if err != nil {
		return BoxOutcome{Result: BoxWasRunning}, err
	}
	if h.byBox() && l.lent == nil {
		no, err := h.awaitSlot(ctx, t, name, fresh)
		switch {
		case err != nil:
			return BoxOutcome{}, err
		case no != "":
			return BoxOutcome{Result: BoxStartFailed, Reason: no}, nil
		}
		defer h.endGrant(boxKey{id, name})
	}
	m := h.boxLock(boxKey{id, name})
	m.Lock()
	defer m.Unlock()
	if t, l, err = h.launchHere(ctx, id); err != nil {
		return BoxOutcome{Result: BoxWasRunning}, err
	}
	out, err := h.startRunning(ctx, t, l, name, fresh, reason)
	out.Tree = domain.Tree(t.BoxDir())
	return out, err
}

// startRunning starts the Box name of the running task t.
func (h *holding) startRunning(ctx context.Context, t domain.Task, l boxLaunch, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	if l.lent != nil {
		return h.startLent(ctx, t, *l.lent, name, fresh)
	}
	if (name != domain.MainBox || fresh) && h.proto < wire.ProtoNamedBox {
		return BoxOutcome{Result: BoxStartFailed, Reason: "this task's host runs one Box per task: its runner is older than named and fresh Boxes"}, nil
	}
	if !h.boxOps() {
		return BoxOutcome{Result: BoxWasRunning}, nil
	}
	no, err := h.sideRefusal(ctx, t, name)
	switch {
	case err != nil:
		return BoxOutcome{}, err
	case no != "":
		return BoxOutcome{Result: BoxStartFailed, Reason: no}, nil
	}
	start, prior, failed, err := h.boxStartOf(ctx, t, l.fence, name, fresh, reason)
	if start.Spec != nil {
		defer h.unpick(start.Spec.Warm)
	}
	if failed != nil || err != nil {
		return *failed, err
	}
	return h.sendBoxStart(ctx, t, name, prior, start)
}

// boxStartOf derives the start from the task's Box rows under the task's own lock: a Box never made gets its spec, a
// stopped one is started as it is, and a new name past domain.MaxBoxes is refused with no row.
func (h *holding) boxStartOf(ctx context.Context, t domain.Task, f wire.Fence, name domain.BoxName, fresh bool, reason string) (wire.BoxStart, domain.BoxState, *BoxOutcome, error) {
	m := h.boxLock(boxKey{task: t.ID})
	m.Lock()
	defer m.Unlock()
	start, boxes, err := h.boxStartBase(ctx, t, f, name)
	if err != nil {
		return start, "", &BoxOutcome{}, err
	}
	prior, known := priorOf(boxes, name)
	if !known && len(boxes) >= domain.MaxBoxes {
		return start, "", &BoxOutcome{Result: BoxStartFailed, Reason: limitReason(name, boxes)}, nil
	}
	made := prior.Made()
	line, failed, err := h.firstLine(ctx, t, name, made || fresh)
	if failed != nil || err != nil {
		return start, prior, failed, err
	}
	// The starting row goes first, so the notes of the start follow it and the run page draws them under the Box.
	if prior != domain.BoxReady && prior != domain.BoxStarting {
		h.boxMovedFresh(ctx, t, name, domain.BoxStarting, reason, fresh && !made)
	}
	if !made {
		start.Spec, start.Fresh = h.specOf(ctx, t, name, line, fresh), fresh
	}
	return start, prior, nil, nil
}

// boxStartBase is a start of the Box name with the hosts its task's spec gives, and the task's Box rows.
func (h *holding) boxStartBase(ctx context.Context, t domain.Task, f wire.Fence, name domain.BoxName) (wire.BoxStart, []domain.NamedBox, error) {
	start := wire.BoxStart{Fence: f, Name: name.Field()}
	hosts, err := h.etcHosts(ctx, t)
	if err != nil {
		return start, nil, err
	}
	start.EtcHosts = hosts
	boxes, err := h.boxStates(ctx, t)
	return start, boxes, err
}

func (h *holding) specOf(ctx context.Context, t domain.Task, name domain.BoxName, line string, fresh bool) *wire.BoxSpec {
	if fresh {
		spec := h.freshSpec(ctx, t)
		return &spec
	}
	spec := h.boxSpec(ctx, t, line)
	spec.Save = h.saves(t, name)
	return &spec
}

func priorOf(boxes []domain.NamedBox, name domain.BoxName) (domain.BoxState, bool) {
	if i := slices.IndexFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name }); i >= 0 {
		return boxes[i].Before(), true
	}
	return "", false
}

func (h *holding) sideRefusal(ctx context.Context, t domain.Task, name domain.BoxName) (string, error) {
	if name == domain.MainBox {
		return "", nil
	}
	err := h.savingRefusal(ctx, t)
	switch {
	case errors.Is(err, domain.ErrRefused):
		return err.Error(), nil
	case err != nil:
		return "", err
	}
	return h.noRoomFor(ctx, t, name)
}

// roomSettled tells a Box whose slot is its task's, or was given before its start came here.
func (h *holding) roomSettled(name domain.BoxName) bool { return name == domain.MainBox || h.byBox() }

// noRoomFor is why the machine has no slot for a Box of t that does not run yet, empty when it has one: a Box inside
// what its task holds takes no more, and one beyond it needs a free slot. The main Box runs in its task's slot. A machine
// whose update is out starts no Box until its next link, which the ask waits for.
func (h *holding) noRoomFor(ctx context.Context, t domain.Task, name domain.BoxName) (string, error) {
	if h.roomSettled(name) {
		return "", nil
	}
	var listed wire.TaskListReply
	if err := call(ctx, h.link, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		return "", fmt.Errorf("box of %s: list the host's tasks: %w", t.ID, err)
	}
	i := slices.IndexFunc(listed.Tasks, func(lt wire.ListedTask) bool { return lt.Task == string(t.ID) })
	if i >= 0 && slices.Contains(runningBoxes(listed.Tasks[i]), name) {
		return "", nil
	}
	m, err := h.c.cfg.Store.Machine(ctx, h.id)
	if err != nil {
		return "", fmt.Errorf("box of %s: read host: %w", t.ID, err)
	}
	if m.Update.State == domain.UpdateUpdating {
		return "", fmt.Errorf("box %s of %s: the host restarts for an update: %w", name, t.ID, domain.ErrLinkMoving)
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return "", fmt.Errorf("box of %s: tasks on the host: %w", t.ID, err)
	}
	boxes, err := h.heldOn(ctx)
	if err != nil {
		return "", fmt.Errorf("box of %s: %w", t.ID, err)
	}
	hs := holders(on)
	up := wire.ListedTask{Fence: fenceOf(t), Parts: []wire.ListedPart{{Name: name.Part(), State: "running"}}}
	held, loose := slotParts(hs, listed.Tasks)
	boxed := heldSlots(hs, boxes)
	with := slotsWith(hs, append(listed.Tasks, up), boxes)
	slots := h.slotsOf(m)
	if with <= held+loose+len(boxed) || with <= slots {
		return "", nil
	}
	return noFreeSlot(name, slots, len(hs), loose, boxed), nil
}

// noFreeSlot is the refusal of a Box for want of a slot: the running tasks hold the slots, and so do the loose Boxes of
// tasks that hold none, when there are any.
func noFreeSlot(name domain.BoxName, slots, tasks, loose int, boxed []domain.BoxHolder) string {
	by := []string{counted(tasks, "running task", "running tasks")}
	if loose > 0 {
		by = append(by, counted(loose, "more running Box", "more running Boxes"))
	}
	for _, b := range boxed {
		by = append(by, b.Said(string(b.Owner)))
	}
	return fmt.Sprintf("this host has no free slot for Box %s: its %d slots are held by %s. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\"", name, slots, andList(by))
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func limitReason(name domain.BoxName, boxes []domain.NamedBox) string {
	names := make([]domain.BoxName, len(boxes))
	for i, b := range boxes {
		names[i] = b.Name
	}
	return domain.BoxLimitRefusal(name, names)
}

// StopBox stops one Box of a running task. A Box the task never made is refused, and one that does not run is left.
func (c *Control) StopBox(ctx context.Context, id domain.TaskID, name domain.BoxName) error {
	h, err := c.holder(ctx, id)
	if err != nil {
		return err
	}
	if h.dropAsk(ctx, boxKey{id, name}, "it was stopped while it waited for a free slot") {
		return nil
	}
	m := h.boxLock(boxKey{id, name})
	m.Lock()
	defer m.Unlock()
	t, l, err := h.launchHere(ctx, id)
	switch {
	case err != nil:
		return err
	case l.lent != nil:
		return notTheTasks(*l.lent)
	}
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name })
	switch {
	case i < 0:
		return fmt.Errorf("box of %s: %w: the task has no Box %s", id, domain.ErrBadBoxName, name)
	case boxes[i].State == domain.BoxStopped || boxes[i].State == domain.BoxFailed:
		return nil
	case !h.boxOps():
		return fmt.Errorf("box of %s: the runner does not stop Boxes: %w", id, domain.ErrRefused)
	}
	stop := wire.BoxStop{Fence: l.fence}
	if h.proto >= wire.ProtoNamedBox {
		stop.Name = string(name)
	}
	if err := call(ctx, h.link, wire.KindBoxStop, stop, nil); err != nil {
		return fmt.Errorf("stop Box %s of %s: %w", name, id, err)
	}
	h.boxNote(ctx, t, domain.PhaseBoxStopped)
	h.boxMoved(ctx, t, name, domain.BoxStopped, "")
	return nil
}

func (c *Control) BoxesOf(ctx context.Context, id domain.TaskID) ([]domain.NamedBox, error) {
	rows, err := c.rowsOf(ctx, id)
	if err != nil {
		return nil, err
	}
	return domain.BoxStatesOf(rows), nil
}

func (h *holding) runningHere(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := h.c.cfg.Store.Load(ctx, id)
	if err != nil {
		return t, fmt.Errorf("box of %s: %w", id, err)
	}
	if !t.State.HasSession() || t.Runner != h.id {
		return t, fmt.Errorf("box of %s: the task is no longer running here: %w", id, domain.ErrNoSession)
	}
	if err := h.c.slotGivenUp(ctx, t); err != nil {
		return t, fmt.Errorf("box of %s: %w", id, err)
	}
	return t, nil
}

// firstLine is the setup line of a Box never made, and empty for one made or fresh, which runs none. A line the settings refuse fails the start, with a row that says why.
func (h *holding) firstLine(ctx context.Context, t domain.Task, name domain.BoxName, none bool) (string, *BoxOutcome, error) {
	if none {
		return "", nil, nil
	}
	line, err := h.setupLine(ctx, t)
	var refused *RefusedStart
	switch {
	case errors.As(err, &refused):
		h.boxMoved(ctx, t, name, domain.BoxFailed, refused.Reason)
		return "", &BoxOutcome{Result: BoxStartFailed, Reason: refused.Reason}, nil
	case err != nil:
		return "", &BoxOutcome{}, fmt.Errorf("box of %s: setup line not read: %w", t.ID, err)
	}
	return line, nil, nil
}

// sendBoxStart asks the runner and records the answer. A busy answer, as from a runner that restarts for an update, or a
// link cut short records nothing and says the link is moving, so the ask waits for the next link and asks again, which
// joins what the runner carried on with, as a task start sent again does.
func (h *holding) sendBoxStart(ctx context.Context, t domain.Task, name domain.BoxName, prior domain.BoxState, start wire.BoxStart) (BoxOutcome, error) {
	var out wire.BoxStartReply
	err := call(ctx, h.link, wire.KindBoxStart, start, &out)
	var we *wire.Error
	switch {
	case errors.As(err, &we) && we.Code == wire.CodeWarmMissing && start.Spec != nil && start.Spec.Warm != nil:
		return h.startCold(ctx, t, name, prior, start)
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		h.boxMoved(ctx, t, name, domain.BoxFailed, we.Msg)
		return BoxOutcome{Result: BoxStartFailed, Reason: we.Msg}, nil
	case err != nil:
		return BoxOutcome{}, fmt.Errorf("box of %s: %w: %w", t.ID, domain.ErrLinkMoving, err)
	}
	stateFailed, err := h.settleState(ctx, t, name, start, out)
	if err != nil {
		return BoxOutcome{}, err
	}
	if prior != domain.BoxReady {
		h.boxMoved(ctx, t, name, domain.BoxReady, "")
	}
	res := BoxOutcome{Result: BoxWasRunning, StateFailed: stateFailed}
	if !prior.Made() {
		res.SetupFailed, res.PutBack, res.StateFailed = cmp.Or(out.SetupFailed, stateFailed), out.PutBack, ""
	}
	if out.Woke {
		res.Result = BoxStartedNow
	}
	if out.Started {
		res.Result, res.Restarted = BoxStartedNow, prior.Made()
		res.setupRan = res.SetupFailed != "" || !prior.Made() && !start.Fresh && start.Spec != nil && start.Spec.Setup != ""
	}
	return res, nil
}
