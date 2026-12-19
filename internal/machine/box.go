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

// extraBoxes counts the running Boxes other than each task's main one: each holds a slot of its own.
func extraBoxes(listed []wire.ListedTask) int {
	n := 0
	for _, lt := range listed {
		n += len(slices.DeleteFunc(runningBoxes(lt), func(b domain.BoxName) bool { return b == domain.MainBox }))
	}
	return n
}

func runningBoxes(lt wire.ListedTask) []domain.BoxName {
	var out []domain.BoxName
	for _, p := range lt.Parts {
		if n, ok := domain.BoxOfPart(p.Name); ok && p.State == "running" {
			out = append(out, n)
		}
	}
	return out
}

// stopBox stops the running Boxes of a done task the runner lists, so a kept task holds no memory. The task is read
// again under every Box's lock: a steer may have reopened it meanwhile, and a command of the reopened task starts a Box.
func (h *holding) stopBox(ctx context.Context, lt wire.ListedTask) error {
	names := runningBoxes(lt)
	if !h.boxOps() || len(names) == 0 {
		return nil
	}
	for _, n := range names {
		m := h.boxLock(boxKey{domain.TaskID(lt.Task), n})
		if !m.TryLock() {
			return nil
		}
		defer m.Unlock()
	}
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	if err != nil || t.State != domain.Done || t.Run != lt.Run {
		return nil //nolint:nilerr // the next tick reads it again
	}
	err = tickCall(ctx, h.link, wire.KindBoxStop, wire.BoxStop{Fence: fenceOf(t)}, nil)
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
	h.log.Info("stopped the Boxes of a done task", "task", t.ID, "run", t.Run, "boxes", len(names))
	return nil
}

func (h *holding) boxNote(ctx context.Context, t domain.Task, phase string) {
	at := h.c.cfg.Clock.Now().UTC().Format(time.RFC3339Nano)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(phase, at)})
}

func (h *holding) boxMoved(ctx context.Context, t domain.Task, name domain.BoxName, s domain.BoxState, why string) {
	h.report(ctx, t.ID, task.Report{Kind: task.BoxMoved, Run: t.Run, Box: s, BoxName: name, Text: why})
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
}

// boxCall is a Box start under way, which every command that asks for the Box meanwhile waits on.
type boxCall struct {
	done chan struct{}
	out  BoxOutcome
	err  error
}

// running is true while the start is under way, and false for none or one whose answer waits for a caller.
func (bc *boxCall) running() bool {
	if bc == nil {
		return false
	}
	select {
	case <-bc.done:
		return false
	default:
		return true
	}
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
	h, ok := c.held(t.Runner)
	if !ok {
		return nil, fmt.Errorf("box of %s: the link moved off this replica: %w", id, domain.ErrLinkMoving)
	}
	return h, nil
}

// EnsureBox gives a running task's desk its Box of that name, starting it when it does not run, and blocks until the
// runner answers. A fresh Box not yet made has no warm state and no setup. Commands that ask while a start is under
// way wait on that start, so the Box is made and set up once. A caller that gives up leaves the start to finish: its
// rows are written all the same, and the next call finds it.
func (c *Control) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	h, err := c.holder(ctx, id)
	if err != nil {
		return BoxOutcome{}, err
	}
	k := boxKey{id, name}
	h.mu.Lock()
	if h.boxCalls == nil {
		h.boxCalls = map[boxKey]*boxCall{}
	}
	bc := h.boxCalls[k]
	if bc == nil {
		bc = &boxCall{done: make(chan struct{})}
		h.boxCalls[k] = bc
		h.wg.Go(func() {
			bc.out, bc.err = h.startBox(context.WithoutCancel(ctx), id, name, fresh, reason)
			bc.out.Reach = reachOf(name)
			h.mu.Lock()
			// An answer is kept for the next start until a caller hears it: its setup may have failed. An error was a
			// start cut short, which the next start sends again.
			if bc.err != nil {
				delete(h.boxCalls, k)
			}
			h.mu.Unlock()
			close(bc.done)
		})
	}
	h.mu.Unlock()
	select {
	case <-bc.done:
		h.mu.Lock()
		if h.boxCalls[k] == bc {
			delete(h.boxCalls, k)
		}
		h.mu.Unlock()
		return bc.out, bc.err
	case <-ctx.Done():
		return BoxOutcome{}, fmt.Errorf("box %s of %s: still starting: %w", name, id, ctx.Err())
	}
}

// startBox sends box.start under the Box's lock, so no tick stops the Box meanwhile, and records how it went.
func (h *holding) startBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	m := h.boxLock(boxKey{id, name})
	m.Lock()
	defer m.Unlock()
	t, err := h.runningHere(ctx, id)
	if err != nil {
		return BoxOutcome{Result: BoxWasRunning}, err
	}
	out, err := h.startRunning(ctx, t, name, fresh, reason)
	out.Tree = domain.Tree(t.BoxDir())
	return out, err
}

// startRunning starts the Box name of the running task t.
func (h *holding) startRunning(ctx context.Context, t domain.Task, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	if (name != domain.MainBox || fresh) && h.proto < wire.ProtoNamedBox {
		return BoxOutcome{Result: BoxStartFailed, Reason: "this task's machine runs one Box per task: its runner is older than named and fresh Boxes"}, nil
	}
	if !h.boxOps() {
		return BoxOutcome{Result: BoxWasRunning}, nil
	}
	if no, err := h.sideRefusal(ctx, t, name); no != "" || err != nil {
		return BoxOutcome{Result: BoxStartFailed, Reason: no}, err
	}
	start, prior, failed, err := h.boxStartOf(ctx, t, name, fresh, reason)
	if failed != nil || err != nil {
		return *failed, err
	}
	return h.sendBoxStart(ctx, t, name, prior, start)
}

// boxStartOf derives the start from the task's Box rows under the task's own lock: a Box never made gets its spec, a
// stopped one is started as it is, and a new name past domain.MaxBoxes is refused with no row.
func (h *holding) boxStartOf(ctx context.Context, t domain.Task, name domain.BoxName, fresh bool, reason string) (wire.BoxStart, domain.BoxState, *BoxOutcome, error) {
	m := h.boxLock(boxKey{task: t.ID})
	m.Lock()
	defer m.Unlock()
	start, boxes, err := h.boxStartBase(ctx, t, name)
	if err != nil {
		return start, "", &BoxOutcome{}, err
	}
	prior, known := priorOf(boxes, name)
	if !known && len(boxes) >= domain.MaxBoxes {
		return start, "", &BoxOutcome{Result: BoxStartFailed, Reason: limitReason(name, boxes)}, nil
	}
	made := prior == domain.BoxReady || prior == domain.BoxStopped
	line, failed, err := h.firstLine(ctx, t, name, made || fresh)
	if failed != nil || err != nil {
		return start, prior, failed, err
	}
	// The starting row goes first, so the notes of the start follow it and the run page draws them under the Box.
	if prior != domain.BoxReady && prior != domain.BoxStarting {
		h.boxMoved(ctx, t, name, domain.BoxStarting, reason)
	}
	if !made {
		start.Spec, start.Fresh = h.specOf(ctx, t, name, line, fresh), fresh
	}
	return start, prior, nil, nil
}

// boxStartBase is a start of the Box name with the hosts its task's spec gives, and the task's Box rows.
func (h *holding) boxStartBase(ctx context.Context, t domain.Task, name domain.BoxName) (wire.BoxStart, []domain.NamedBox, error) {
	start := wire.BoxStart{Fence: fenceOf(t), Name: name.Field()}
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
		return boxes[i].State, true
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

// noRoomFor is why the machine has no slot for a Box of t that does not run yet, empty when it has one. The main Box
// runs in its task's slot. A machine whose update is out takes no Box, as placement gives it no task.
func (h *holding) noRoomFor(ctx context.Context, t domain.Task, name domain.BoxName) (string, error) {
	if name == domain.MainBox {
		return "", nil
	}
	var listed wire.TaskListReply
	if err := call(ctx, h.link, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		return "", fmt.Errorf("box of %s: list the machine's tasks: %w", t.ID, err)
	}
	i := slices.IndexFunc(listed.Tasks, func(lt wire.ListedTask) bool { return lt.Task == string(t.ID) })
	if i >= 0 && slices.Contains(runningBoxes(listed.Tasks[i]), name) {
		return "", nil
	}
	m, err := h.c.cfg.Store.Machine(ctx, h.id)
	if err != nil {
		return "", fmt.Errorf("box of %s: read machine: %w", t.ID, err)
	}
	if m.Update.State == domain.UpdateUpdating {
		return fmt.Sprintf("this machine is updating, so it starts no Box %s now; try again in a minute or two", name), nil
	}
	extra := extraBoxes(listed.Tasks)
	if freeSlots(h.slots, m, extra) > 0 {
		return "", nil
	}
	return fmt.Sprintf("this machine has no free slot for Box %s: its %d slots are taken by %s and %s", name, h.slots,
		counted(m.Running, "running task", "running tasks"), counted(extra, "more running Box", "more running Boxes")), nil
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
	m := h.boxLock(boxKey{id, name})
	m.Lock()
	defer m.Unlock()
	t, err := h.runningHere(ctx, id)
	if err != nil {
		return err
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
	stop := wire.BoxStop{Fence: fenceOf(t)}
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

// sendBoxStart asks the runner and records the answer. A link cut short records nothing: the runner may carry on.
func (h *holding) sendBoxStart(ctx context.Context, t domain.Task, name domain.BoxName, prior domain.BoxState, start wire.BoxStart) (BoxOutcome, error) {
	var out wire.BoxStartReply
	err := call(ctx, h.link, wire.KindBoxStart, start, &out)
	var we *wire.Error
	switch {
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		h.boxMoved(ctx, t, name, domain.BoxFailed, we.Msg)
		return BoxOutcome{Result: BoxStartFailed, Reason: we.Msg}, nil
	case err != nil:
		return BoxOutcome{}, fmt.Errorf("box of %s: %w", t.ID, err)
	}
	stateFailed, err := h.settleState(ctx, t, name, start, out)
	if err != nil {
		return BoxOutcome{}, err
	}
	if prior != domain.BoxReady {
		h.boxMoved(ctx, t, name, domain.BoxReady, "")
	}
	res := BoxOutcome{Result: BoxWasRunning, StateFailed: stateFailed}
	if prior != domain.BoxReady && prior != domain.BoxStopped {
		res.SetupFailed, res.PutBack, res.StateFailed = cmp.Or(out.SetupFailed, stateFailed), out.PutBack, ""
	}
	if out.Started {
		res.Result, res.Restarted = BoxStartedNow, prior == domain.BoxReady || prior == domain.BoxStopped
	}
	return res, nil
}

// boxStates folds the task's rows to its Boxes. A runner before lazy Boxes made main with the task, and no other.
func (h *holding) boxStates(ctx context.Context, t domain.Task) ([]domain.NamedBox, error) {
	if !h.lazy() {
		return []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}, nil
	}
	rows, err := h.c.rowsOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	return domain.BoxStatesOf(rows), nil
}

func (c *Control) rowsOf(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error) {
	var rows []domain.EventRow
	after := int64(0)
	for {
		page, err := c.cfg.Store.EventsAfter(ctx, id, after, rowPage)
		if err != nil {
			return nil, fmt.Errorf("box of %s: read its rows: %w", id, err)
		}
		rows = append(rows, page...)
		if len(page) < rowPage {
			return rows, nil
		}
		after = page[len(page)-1].Seq
	}
}

const rowPage = 500
