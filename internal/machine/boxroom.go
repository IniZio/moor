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
	"github.com/IniZio/moor/internal/wire"
)

// boxRoom is what a link knows of the Boxes on its host beyond rows and listings. mu is held over each count that gives
// a slot, so two starts never take the same one.
type boxRoom struct {
	mu      sync.Mutex
	seeded  bool
	listed  []wire.ListedTask
	granted map[boxKey]*grant
	asks    []*slotAsk
	// given counts the slots given since the link came up, so a pass stores a room with those given while it ran.
	given     int
	seen      int
	wakeWaits bool
	started   time.Time
}

// grant is a Box whose start or wake has its slot. One that ended is dropped at the next listing, which shows the Box.
type grant struct{ ended bool }

// slotAsk is the first Box of a task, which waits for a slot of its host.
type slotAsk struct {
	key     boxKey
	slots   int
	since   time.Time
	stopped chan struct{}
}

// slotWaitListing bounds the listing a count reads, as a tick may wait behind it within domain.LinkFresh.
const slotWaitListing = 4 * time.Second

func (h *holding) byBox() bool { return h.peer.RoomByBox && h.lazy() }

// listTasks asks the runner what it holds and keeps the answer as the newest listing.
func (h *holding) listTasks(ctx context.Context) ([]wire.ListedTask, error) {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	return h.relist(ctx)
}

func (h *holding) relist(ctx context.Context) ([]wire.ListedTask, error) {
	var ended []boxKey
	for k, g := range h.room.granted {
		if g.ended {
			ended = append(ended, k)
		}
	}
	var listed wire.TaskListReply
	if err := tickCall(ctx, h.link, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		return nil, err
	}
	for _, k := range ended {
		delete(h.room.granted, k)
	}
	h.room.listed = listed.Tasks
	return listed.Tasks, nil
}

// seed takes up, once a link, the starts and waits the rows of the host's tasks tell, as an older link left them.
func (h *holding) seed(ctx context.Context) error {
	if h.room.seeded {
		return nil
	}
	left, err := h.leftStarting(ctx)
	if err != nil {
		return err
	}
	for _, s := range left {
		if s.since.IsZero() {
			h.grant(s.key)
			continue
		}
		h.room.asks = append(h.room.asks, &slotAsk{key: s.key, slots: s.slots, since: s.since, stopped: make(chan struct{})})
	}
	slices.SortStableFunc(h.room.asks, func(a, b *slotAsk) int { return a.since.Compare(b.since) })
	h.room.seeded = true
	return nil
}

func (h *holding) grant(k boxKey) *grant {
	if h.room.granted == nil {
		h.room.granted = map[boxKey]*grant{}
	}
	g := h.room.granted[k]
	if g == nil {
		g = &grant{}
		h.room.granted[k] = g
	}
	g.ended = false
	return g
}

func (h *holding) endGrant(k boxKey) {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	if g := h.room.granted[k]; g != nil {
		g.ended = true
	}
}

// awaitSlot has the start of Box name of t wait for a slot of its host, oldest ask first, until it has one, its task
// ends or the link does. A task with a Box up waits for none, as it would hold one meanwhile: it is refused with why.
func (h *holding) awaitSlot(ctx context.Context, t domain.Task, name domain.BoxName, fresh bool) (string, error) {
	k := boxKey{t.ID, name}
	var ask *slotAsk
	for {
		next, no, err := h.trySlot(ctx, t, k, fresh)
		if err == nil {
			ask = next
		}
		if ask == nil {
			return no, err
		}
		select {
		case <-h.link.Done():
			return "", fmt.Errorf("box %s of %s: it waits for a slot: %w", name, t.ID, domain.ErrLinkMoving)
		case <-ask.stopped:
			return fmt.Sprintf("Box %s was stopped while it waited for a free slot", name), nil
		case <-time.After(h.c.cfg.Tick):
		}
		cur, err := h.runningHere(ctx, t.ID)
		switch {
		case err == nil:
			t = cur
		case errors.Is(err, domain.ErrNoSession), errors.Is(err, domain.ErrRefused), errors.Is(err, domain.ErrNotFound):
			h.dropAsk(ctx, k, "its task no longer waits for a slot")
			return "", err
		}
	}
}

// trySlot gives the start its slot, tells why it gets none, or gives the ask it waits on.
func (h *holding) trySlot(ctx context.Context, t domain.Task, k boxKey, fresh bool) (*slotAsk, string, error) {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	if err := h.seed(ctx); err != nil {
		return nil, "", fmt.Errorf("box of %s: %w", t.ID, err)
	}
	if slices.Contains(h.boxesListed(t.ID, runningBoxes), k.name) {
		h.grant(k)
		return nil, "", nil
	}
	m, u, err := h.countBoxes(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("box of %s: %w", t.ID, err)
	}
	if m.Update.State == domain.UpdateUpdating {
		return nil, "", fmt.Errorf("box %s of %s: the host restarts for an update: %w", k.name, t.ID, domain.ErrLinkMoving)
	}
	slots, up := h.slotsOf(m), u.up[t.ID]
	if slices.Contains(up, k.name) {
		h.grant(k)
		return nil, "", nil
	}
	adds := max(t.Slots(), len(up)+1) - u.of[t.ID]
	fits := !h.room.wakeWaits && u.taken+u.wakes+adds <= slots
	i := slices.IndexFunc(h.room.asks, func(a *slotAsk) bool { return a.key == k })
	switch {
	case adds <= 0, fits && (i == 0 || len(h.room.asks) == 0):
		h.give(ctx, k, max(adds, 0))
		return nil, "", nil
	case len(up) > 0:
		return nil, h.refuse(ctx, t, k, i, h.fullFor(k.name, m, u)+" A task that has a Box does not wait for another. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""), nil
	case adds > slots:
		return nil, h.refuse(ctx, t, k, i, fmt.Sprintf("this task declares %d Boxes at once, and its host runs %s", adds, counted(slots, "Box", "Boxes"))), nil
	case i >= 0:
		return h.room.asks[i], "", nil
	}
	ask := &slotAsk{key: k, slots: adds, since: h.c.cfg.Clock.Now(), stopped: make(chan struct{})}
	h.room.asks = append(h.room.asks, ask)
	h.boxMovedFresh(ctx, t, k.name, domain.BoxQueued, h.fullFor(k.name, m, u)+" It starts by itself once it has one.", fresh)
	h.patchRoom(ctx, 0)
	return ask, "", nil
}

// refuse ends ask i of Box k, none below zero, and gives why back.
func (h *holding) refuse(ctx context.Context, t domain.Task, k boxKey, i int, why string) string {
	if i >= 0 {
		h.cutAsk(i)
		h.boxMoved(ctx, t, k.name, domain.BoxFailed, why)
		h.patchRoom(ctx, 0)
	}
	return why
}

func (h *holding) fullFor(name domain.BoxName, m domain.Machine, u boxUse) string {
	r := domain.Room{ByBox: true, Slots: h.slotsOf(m), Taken: u.taken, Holders: u.holders, Boxes: u.boxes}
	lead := "Box " + string(name) + " waits for a free slot."
	if u.taken < r.Slots {
		return lead + " Others asked for one before it."
	}
	return fullHost(lead, cmp.Or(m.Name, string(h.id)), r)
}

func (h *holding) countBoxes(ctx context.Context) (domain.Machine, boxUse, error) {
	listing, cancel := context.WithTimeout(ctx, slotWaitListing)
	defer cancel()
	listed, err := h.relist(listing)
	if err != nil {
		return domain.Machine{}, boxUse{}, fmt.Errorf("list the host's tasks: %w: %w", domain.ErrLinkMoving, err)
	}
	m, err := h.c.cfg.Store.Machine(ctx, h.id)
	if err != nil {
		return m, boxUse{}, fmt.Errorf("read host: %w", err)
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return m, boxUse{}, fmt.Errorf("tasks on the host: %w", err)
	}
	held, err := h.heldOn(ctx)
	if err != nil {
		return m, boxUse{}, err
	}
	u := useOf(on, listed, held, h.room.granted)
	for _, w := range h.endedLines(ctx, on) {
		u.wakes += u.wakeAdds(w, h.boxesListed(w.t.ID, pausedBoxes))
	}
	return m, u, nil
}

func (h *holding) give(ctx context.Context, k boxKey, slots int) {
	h.grant(k)
	h.cutAsk(slices.IndexFunc(h.room.asks, func(a *slotAsk) bool { return a.key == k }))
	h.room.given += slots
	h.patchRoom(ctx, slots)
}

func (h *holding) cutAsk(i int) {
	if i >= 0 {
		h.room.asks = slices.Delete(h.room.asks, i, i+1)
	}
}

// dropAsk ends the wait of Box k with why, its row as it was before, and tells whether there was one.
func (h *holding) dropAsk(ctx context.Context, k boxKey, why string) bool {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	i := slices.IndexFunc(h.room.asks, func(a *slotAsk) bool { return a.key == k })
	if i < 0 {
		return false
	}
	close(h.room.asks[i].stopped)
	h.cutAsk(i)
	h.patchRoom(ctx, 0)
	t, err := h.c.cfg.Store.Load(ctx, k.task)
	if err != nil {
		return true
	}
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		return true
	}
	to := domain.BoxFailed
	if prior, _ := priorOf(boxes, k.name); prior.Made() {
		to, why = domain.BoxStopped, ""
	}
	h.boxMoved(ctx, t, k.name, to, why)
	return true
}

// patchRoom stores the room of the last pass with slots more taken and the asks as they are now, so a Box a person
// makes before the next pass does not take them too.
func (h *holding) patchRoom(ctx context.Context, slots int) {
	if !h.kept.known || h.kept.room == nil {
		return
	}
	r := *h.kept.room
	r.Free, r.Taken, r.Asks = max(r.Free-slots, 0), r.Taken+slots, h.askList()
	h.noteRoom(ctx, &r)
}

func (h *holding) askList() []domain.QueuedTask {
	var out []domain.QueuedTask
	for _, a := range h.room.asks {
		if !slices.ContainsFunc(out, func(q domain.QueuedTask) bool { return q.ID == a.key.task }) {
			out = append(out, domain.QueuedTask{ID: a.key.task, Slots: a.slots})
		}
	}
	return out
}

// wakeableByBox is wakeable on a host whose number counts Boxes. Each wake that fits has its slots from here on.
func (h *holding) wakeableByBox(ctx context.Context, m domain.Machine) ([]wakeLine, domain.Room, error) {
	boxWakes := h.takeBoxes(ctx, m)
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	on, u, err := h.passUse(ctx)
	if err != nil {
		return nil, domain.Room{}, err
	}
	r := domain.Room{
		ByBox: true, Slots: h.slotsOf(m), Taken: u.taken, Holders: u.holders, Boxes: u.boxes,
		Updating: m.Update.State == domain.UpdateUpdating,
		Draining: !m.DrainingSince.IsZero(), Proto: h.proto, Typed: h.c.cfg.Lock != nil,
	}
	var out []wakeLine
	shut := r.Updating || !m.RevokedAt.IsZero()
	for _, w := range append(h.endedLines(ctx, on), boxWakes...) {
		if h.fitWake(&r, u, w, shut) {
			out = append(out, w)
		} else if w.box != "" {
			h.noteQueued(ctx, w.t, fullHost("No free slot to wake Box "+string(w.box)+".", cmp.Or(m.Name, string(m.ID)), r)+" This task starts once a slot is free.")
		}
	}
	if !shut {
		r.Free = max(r.Slots-r.Taken, 0)
	}
	h.room.wakeWaits, h.room.seen = r.Wake != nil, h.room.given
	return out, r, nil
}

// passUse is the host's tasks and the slots taken, from the listing this pass already read.
func (h *holding) passUse(ctx context.Context) ([]domain.Task, boxUse, error) {
	if err := h.seed(ctx); err != nil {
		return nil, boxUse{}, err
	}
	if h.room.listed == nil {
		if _, err := h.relist(ctx); err != nil {
			return nil, boxUse{}, err
		}
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return nil, boxUse{}, fmt.Errorf("tasks on the host: %w", err)
	}
	held, err := h.heldOn(ctx)
	if err != nil {
		return nil, boxUse{}, err
	}
	return on, useOf(on, h.room.listed, held, h.room.granted), nil
}

func (h *holding) endedLines(ctx context.Context, on []domain.Task) []wakeLine {
	var out []wakeLine
	for _, t := range on {
		if w, ok := h.endedLine(ctx, t); ok {
			out = append(out, w)
		}
	}
	return out
}

// fitWake takes the slots of w in r when they fit. The first that does not is the one r waits for, which later ones do
// not pass.
func (h *holding) fitWake(r *domain.Room, u boxUse, w wakeLine, shut bool) bool {
	paused := h.boxesListed(w.t.ID, pausedBoxes)
	adds := u.wakeAdds(w, paused)
	switch {
	case shut:
		return false
	case adds > 0 && (r.Wake != nil || r.Taken+adds > r.Slots):
		if r.Wake == nil {
			r.Wake = &domain.QueuedTask{ID: w.t.ID, Slots: adds}
		}
		return false
	}
	for _, k := range wakeKeys(w, paused) {
		h.grant(k)
	}
	if adds > 0 && w.box == "" && !slices.Contains(r.Holders, w.t.ID) {
		r.Holders = append(slices.Clone(r.Holders), w.t.ID)
	}
	r.Taken += adds
	return true
}

func (h *holding) boxesListed(id domain.TaskID, in func(wire.ListedTask) []domain.BoxName) []domain.BoxName {
	for _, lt := range h.room.listed {
		if lt.Task == string(id) {
			return in(lt)
		}
	}
	return nil
}

func wakeKeys(w wakeLine, paused []domain.BoxName) []boxKey {
	if w.box != "" {
		return []boxKey{{w.t.InBox, domain.MainBox}}
	}
	out := make([]boxKey, len(paused))
	for i, n := range paused {
		out[i] = boxKey{w.t.ID, n}
	}
	return out
}

// wokenAll ends what the wakes of a pass kept for them, woken or held back.
func (h *holding) wokenAll(ws []wakeLine) {
	if !h.byBox() {
		return
	}
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	for _, w := range ws {
		for _, k := range wakeKeys(w, h.boxesListed(w.t.ID, pausedBoxes)) {
			if g := h.room.granted[k]; g != nil {
				g.ended = true
			}
		}
	}
}

// startSettles is how long a pass holds the next start back for one under way: the host's free memory and processors
// are read at one moment, and show a start only once its agent runs.
const startSettles = time.Minute

// paced keeps one start of a pass, and none while an earlier one of this link is still under way.
func (h *holding) paced(ctx context.Context, starts []domain.TaskID) []domain.TaskID {
	if !h.byBox() || len(starts) == 0 {
		return starts
	}
	now := h.c.cfg.Clock.Now()
	if now.Sub(h.room.started) < startSettles {
		on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
		if err != nil || slices.ContainsFunc(on, func(t domain.Task) bool { return t.State == domain.Starting }) {
			return nil
		}
	}
	h.room.started = now
	return starts[:1]
}

// boxesOfTasks names the tasks whose Boxes hold slots, as a sentence lists them.
func boxesOfTasks(ids []domain.TaskID) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = string(id)
	}
	if len(names) == 1 {
		return "the Box of task " + names[0]
	}
	return "the Boxes of tasks " + andList(names)
}
