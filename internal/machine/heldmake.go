package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldFence is the one launch of a held Box, which is made once and never launched again.
func heldFence(key domain.TaskID) wire.Fence { return wire.Fence{Task: string(key), Run: 1, Gen: 1} }

// MakeBox makes owner's held Box of name, or of a name moor picks when it is empty, on a linked host with a free slot whose
// runner serves box.make. The row starts creating, and the replica that holds the host's link makes the Box. With no
// such host it makes no row and answers a domain.BoxRefusal, which is a domain.ErrLinkMoving too while the host restarts.
func (c *Control) MakeBox(ctx context.Context, owner domain.Person, name string) (domain.Box, error) {
	return c.MakeBoxFor(ctx, owner, name, domain.DefaultSleepAfter, domain.Repo{}, "")
}

// MakeBoxFor is MakeBox of a Box that sleeps by itself after sleepAfter without use, never when it is zero, made for
// repo: checked out and set up in it while it is made, none for the zero Repo. It is made on host, or for none on the
// default host, when there is one. Who may make it is the caller's check.
func (c *Control) MakeBoxFor(ctx context.Context, owner domain.Person, name string, sleepAfter time.Duration, repo domain.Repo, host domain.RunnerID) (domain.Box, error) {
	if c.cfg.Boxes == nil {
		return domain.Box{}, errors.New("make Box: this portal keeps no held Boxes")
	}
	n, err := c.boxNameFor(ctx, owner, name)
	if err != nil {
		return domain.Box{}, err
	}
	switch b, err := c.cfg.Boxes.BoxNamed(ctx, owner, n); {
	case err == nil && b.State != domain.HeldBoxDeleted:
		return domain.Box{}, fmt.Errorf("make Box %s of %s: %w", n, owner, domain.ErrExists)
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return domain.Box{}, fmt.Errorf("make Box %s of %s: %w", n, owner, err)
	}
	ms, err := c.cfg.Store.Machines(ctx)
	if err != nil {
		return domain.Box{}, fmt.Errorf("make Box %s: %w", n, err)
	}
	all, err := c.cfg.Boxes.AllBoxes(ctx)
	if err != nil {
		return domain.Box{}, fmt.Errorf("make Box %s: %w", n, err)
	}
	now := c.cfg.Clock.Now()
	asked := host
	host, refusal := hostOrDefault(n, asked, ms, all, now, repo != (domain.Repo{}))
	if refusal != "" {
		return domain.Box{}, fmt.Errorf("make Box %s: %w", n, refusedMake(n, refusal, restartingHost(asked, ms, now)))
	}
	b, err := c.cfg.Boxes.MakeBox(ctx, domain.Box{Owner: owner, Name: n, Host: host, Repo: repo, State: domain.HeldBoxCreating, SleepAfter: sleepAfter, CreatedAt: now, ChangedAt: now})
	if err != nil {
		return domain.Box{}, fmt.Errorf("make Box %s of %s: %w", n, owner, err)
	}
	if h, ok := c.held(host); ok {
		h.settleBox(ctx, b, "")
	}
	return b, nil
}

// AllBoxes lists every held Box.
func (c *Control) AllBoxes(ctx context.Context) ([]domain.Box, error) {
	if c.cfg.Boxes == nil {
		return nil, nil
	}
	return c.cfg.Boxes.AllBoxes(ctx) //nolint:wrapcheck // the store names what it read
}

// boxNameFor is name read as a Box name, or with none the first of box, box-2, box-3 and on that owner holds no Box of.
func (c *Control) boxNameFor(ctx context.Context, owner domain.Person, name string) (domain.BoxName, error) {
	if name != "" {
		return domain.HeldBoxName(name) //nolint:wrapcheck // its error is the sentence a person reads
	}
	have, err := c.cfg.Boxes.Boxes(ctx, owner)
	if err != nil {
		return "", fmt.Errorf("name a Box of %s: %w", owner, err)
	}
	for i := 1; ; i++ {
		n := domain.BoxName("box")
		if i > 1 {
			n = domain.BoxName("box-" + strconv.Itoa(i))
		}
		if !slices.ContainsFunc(have, func(b domain.Box) bool { return b.Name == n }) {
			return n, nil
		}
	}
}

// hostOrDefault is hostForBox kept to the host asked for, or for none to the default host, when there is one.
func hostOrDefault(name domain.BoxName, asked domain.RunnerID, ms []domain.Machine, boxes []domain.Box, now time.Time, forRepo bool) (domain.RunnerID, string) {
	only := cmp.Or(asked, domain.DefaultHost(ms))
	if only == "" {
		return hostForBox(name, ms, boxes, now, forRepo)
	}
	i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == only && m.Joined() })
	if i < 0 {
		return "", "The host asked for was removed."
	}
	m := ms[i]
	host, why := hostForBox(name, ms[i:i+1], boxes, now, forRepo)
	switch {
	case host != "":
		return host, ""
	case m.State(now) == domain.MachineDraining || m.Room != nil && m.Room.Draining:
		return "", fmt.Sprintf("%s is draining and takes no new Box.", m.Name)
	case m.State(now) != domain.MachineLinked || m.Room == nil:
		return "", fmt.Sprintf("%s is not linked. Box %s can be made once it has linked.", m.Name, name)
	case m.Room.Updating:
		return "", fmt.Sprintf("%s is updating. Box %s can be made once it has updated.", m.Name, name)
	case m.Room.Proto >= wire.ProtoHeldBox && (!forRepo || m.Room.Proto >= wire.ProtoBoxRepo):
		return "", fullHost(fmt.Sprintf("%s has no free slot for Box %s.", m.Name, name), m.Name, liveRoom(m.ID, *m.Room, boxes))
	}
	return "", why
}

// refusedMake is the refusal of Box name for why, or for the host back, when one is named, whose restart a caller may wait out.
func refusedMake(name domain.BoxName, why, back string) error {
	if back == "" {
		return domain.BoxRefusal(why)
	}
	return fmt.Errorf("%w: %w", domain.BoxRefusal(fmt.Sprintf("%s is restarting. Box %s can be made once it is back. Try again in a minute.", back, name)), domain.ErrLinkMoving)
}

// restartingHost names the host that will take a Box once its restart ends: the one asked for, the default, or with
// neither any while no host is up. It is empty when no such host restarts.
func restartingHost(asked domain.RunnerID, ms []domain.Machine, now time.Time) string {
	only, back := cmp.Or(asked, domain.DefaultHost(ms)), ""
	for _, m := range ms {
		switch {
		case only != "" && m.ID != only, !m.DrainingSince.IsZero():
		case m.State(now) == domain.MachineLinked && m.Room != nil && !m.Room.Updating:
			return ""
		case m.Relinks(now):
			back = cmp.Or(back, m.Name, string(m.ID))
		}
	}
	return back
}

// hostForBox is the linked host with the most free slots for Box name whose runner serves box.make, of a repository too
// when forRepo, or else why none takes it, in words for the person making the Box: the slot refusal of the fullest host that serves it, or the old
// runner's when none does.
func hostForBox(name domain.BoxName, ms []domain.Machine, boxes []domain.Box, now time.Time, forRepo bool) (domain.RunnerID, string) {
	return hostForBoxStart(name, ms, boxes, now, forRepo, false)
}

// hostForBoxStart is hostForBox for a Box whose start needs a warm state when needWarm, which a host that cannot save
// warm states does not take. No Box says so yet, so MakeBox passes false.
func hostForBoxStart(name domain.BoxName, ms []domain.Machine, boxes []domain.Box, now time.Time, forRepo, needWarm bool) (domain.RunnerID, string) {
	need := wire.ProtoHeldBox
	if forRepo {
		need = wire.ProtoBoxRepo
	}
	best, most, old, full, fullSlots := domain.RunnerID(""), 0, "", "", 0
	for _, m := range ms {
		free, why := roomForBox(name, m, boxes, now, need, needWarm)
		switch {
		case free > most:
			best, most = m.ID, free
		case why.old:
			old = cmp.Or(old, why.text)
		case why.text != "" && why.slots > fullSlots:
			full, fullSlots = why.text, why.slots
		}
	}
	if best != "" {
		return best, ""
	}
	return "", cmp.Or(full, old, "No host is linked to make Box "+string(name)+" on. The Box can be made once a host has linked.")
}

type roomRefusal struct {
	text  string
	slots int
	old   bool
}

// roomForBox is the slots m has free for Box name on a runner of proto need or newer, or why it takes none; nothing for a host not linked or about to stop.
func roomForBox(name domain.BoxName, m domain.Machine, boxes []domain.Box, now time.Time, need int, needWarm bool) (int, roomRefusal) {
	r := m.Room
	switch {
	case m.State(now) != domain.MachineLinked || r == nil || r.Updating || r.Draining:
		return 0, roomRefusal{}
	case needWarm && m.Can != nil && !m.Can.Warm:
		return 0, roomRefusal{}
	case r.Proto < need:
		return 0, roomRefusal{old: true, text: fmt.Sprintf("No host can make Box %s yet. %s's runner is updating or too old, and the Box can be made once it has updated.", name, cmp.Or(m.Name, string(m.ID)))}
	}
	if live := liveRoom(m.ID, *r, boxes); live.TakesBox() {
		return live.Free, roomRefusal{}
	}
	return 0, roomRefusal{slots: r.Slots, text: fullHost("No host has a free slot for Box "+string(name)+".", cmp.Or(m.Name, string(m.ID)), liveRoom(m.ID, *r, boxes))}
}

// liveRoom is the room of host's last pass with the held Boxes as their rows are now: one that took a slot then and
// sleeps or is gone gives it back, and one that took a slot since takes one more.
func liveRoom(host domain.RunnerID, r domain.Room, boxes []domain.Box) domain.Room {
	r.Free -= unroomed(host, r, boxes)
	var kept []domain.BoxHolder
	for _, h := range r.Boxes {
		if i := slices.IndexFunc(boxes, func(b domain.Box) bool { return b.Key == h.Key }); i < 0 || boxes[i].State.TakesSlot() {
			kept = append(kept, h)
			continue
		}
		r.Free, r.Taken = r.Free+1, r.Taken-1
	}
	r.Boxes = kept
	return r
}

// fullHost is the sentence for a person whose Box found host's slots all taken, lead first, naming what holds them.
func fullHost(lead, host string, r domain.Room) string {
	var by []string
	switch {
	case len(r.Holders) == 0:
	case r.ByBox:
		by = append(by, boxesOfTasks(r.Holders))
	default:
		by = append(by, counted(len(r.Holders), "running task", "running tasks"))
	}
	if loose := max(r.Taken-len(r.Holders)-len(r.Boxes), 0); loose > 0 && !r.ByBox {
		by = append(by, counted(loose, "more running Box", "more running Boxes"))
	}
	for _, b := range r.Boxes {
		by = append(by, b.Said(string(b.Owner)))
	}
	slots, verb := counted(r.Slots, "slot", "slots"), "are"
	if r.Slots == 1 {
		verb = "is"
	}
	return fmt.Sprintf("%s %s's %s %s held by %s.", lead, host, slots, verb, cmp.Or(andList(by), "other work"))
}

// unroomed counts the held Boxes on host that take a slot and that the room's last pass did not count yet.
func unroomed(host domain.RunnerID, r domain.Room, boxes []domain.Box) int {
	n := 0
	for _, b := range boxes {
		if b.Host == host && b.State.TakesSlot() && b.Task == "" && !slices.ContainsFunc(r.Boxes, func(h domain.BoxHolder) bool { return h.Key == b.Key }) {
			n++
		}
	}
	return n
}

// DeleteBox marks by's Box deleted, ref being its id or a name by holds. Its host's link stops it, removes its containers,
// networks and volumes and then its row, on this pass or, for a host away now, once it links again.
func (c *Control) DeleteBox(ctx context.Context, by domain.Person, ref string) error {
	if c.cfg.Boxes == nil {
		return fmt.Errorf("delete Box %s: %w", ref, domain.ErrNotFound)
	}
	b, err := c.BoxOf(ctx, by, ref)
	if err != nil {
		return err
	}
	if err := b.Allows(by, domain.ActDelete); err != nil {
		return err //nolint:wrapcheck // its error is the sentence a person reads
	}
	if err := workedIn(b); err != nil {
		return fmt.Errorf("delete Box %s: %w", b.Key, err)
	}
	if b.State != domain.HeldBoxDeleted {
		if err := c.cfg.Boxes.SetBoxState(ctx, b.Key, b.Host, domain.HeldBoxDeleted, c.cfg.Clock.Now()); err != nil {
			return fmt.Errorf("delete Box %s: %w", b.Key, err)
		}
		b.State = domain.HeldBoxDeleted
	}
	if h, ok := c.held(b.Host); ok {
		h.settleBox(ctx, b, "")
	}
	return nil
}

// BoxOf is the held Box ref names for by: its id, or a name by holds.
func (c *Control) BoxOf(ctx context.Context, by domain.Person, ref string) (domain.Box, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		return c.cfg.Boxes.BoxByKey(ctx, domain.HeldBoxKey(id)) //nolint:wrapcheck // the store names the key
	}
	n, err := domain.ParseBoxName(ref)
	if err != nil {
		return domain.Box{}, fmt.Errorf("box %q: %w", ref, domain.ErrNotFound)
	}
	return c.cfg.Boxes.BoxNamed(ctx, by, n) //nolint:wrapcheck // the store names the Box
}

// settleHeld brings each held Box on the host to what its row says, its main Box as listed names it, and puts one to
// sleep whose row says it sleeps by now.
func (h *holding) settleHeld(ctx context.Context, listed []wire.ListedTask) error {
	boxes, err := h.heldOn(ctx)
	for _, b := range boxes {
		h.settleBox(ctx, b, mainListed(listed, b.Key))
	}
	return errors.Join(err, h.settleCommands(ctx))
}

// mainListed is the state the runner lists the main Box of key in, wire.PartMissing when it lists the Box's
// launch with no main Box, and empty when it lists no such launch.
func mainListed(listed []wire.ListedTask, key domain.TaskID) string {
	i := slices.IndexFunc(listed, func(lt wire.ListedTask) bool { return lt.Task == string(key) })
	if i < 0 {
		return ""
	}
	for _, p := range listed[i].Parts {
		if p.Name == domain.MainBox.Part() {
			return p.State
		}
	}
	return wire.PartMissing
}

// settleBox makes a Box being made, stops a deleted one and removes its row, and wakes or pauses one whose main Box is
// listed in main otherwise than its row says, in the background and one call at a time per Box. A call cut short leaves
// the row as it was, for the next pass.
func (h *holding) settleBox(ctx context.Context, b domain.Box, main string) {
	var do func(context.Context, domain.Box) error
	switch {
	case b.State == domain.HeldBoxCreating && h.proto >= wire.ProtoHeldBox:
		do = h.makeHeld
	case b.State == domain.HeldBoxDeleted:
		do = h.dropHeld
	case b.State == domain.HeldBoxRunning && (main == "paused" || main == wire.PartMissing):
		do = func(ctx context.Context, b domain.Box) error { return h.startHeld(ctx, b.Key) }
	case b.State == domain.HeldBoxAsleep && main == "running":
		do = func(ctx context.Context, b domain.Box) error { return h.sleepHeld(ctx, b.Key, false) }
	case main == "running" && b.SleepsBy(h.c.cfg.Clock.Now()):
		do = func(ctx context.Context, b domain.Box) error { return h.sleepHeld(ctx, b.Key, true) }
	default:
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.settling[b.Key] {
		return
	}
	if h.settling == nil {
		h.settling = map[domain.TaskID]bool{}
	}
	h.settling[b.Key] = true
	h.wg.Go(func() {
		if err := do(context.WithoutCancel(ctx), b); err != nil {
			h.log.Warn("held Box not settled", "box", b.Key, "state", b.State, "err", err)
		}
		h.mu.Lock()
		delete(h.settling, b.Key)
		h.mu.Unlock()
	})
}

// makeHeld has the host make b, check out its repository and run its setup line, and records the Box running, or failed
// with why: the host's first line, or a refusal whole, as a failed setup's last lines are a person's to read.
func (h *holding) makeHeld(ctx context.Context, b domain.Box) error {
	m, err := h.boxMake(ctx, b)
	if err == nil {
		err = call(ctx, h.link, wire.KindBoxMake, m, &wire.BoxMakeReply{})
	}
	to, reason := domain.HeldBoxRunning, ""
	var we *wire.Error
	var refused *RefusedStart
	switch {
	case err == nil:
	case errors.As(err, &refused):
		to, reason = domain.HeldBoxFailed, refused.Reason
	case errors.As(err, &we) && we.Code == wire.CodeRefused:
		to, reason = domain.HeldBoxFailed, we.Msg
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		to = domain.HeldBoxFailed
		reason, _ = failureOf(we.Msg)
	case errors.As(err, &we) && we.Code == wire.CodeBusy && we.Msg != b.Reason:
		to, reason = domain.HeldBoxCreating, we.Msg
	default:
		return fmt.Errorf("make Box %s: %w", b.Key, err)
	}
	err = h.c.cfg.Boxes.MoveBox(ctx, b.Key, domain.HeldBoxCreating, to, reason, h.c.cfg.Clock.Now())
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	return err //nolint:wrapcheck // the store names the Box
}

// boxMake is what the host makes b from: its proxies' access and the images, and for a Box made for a repository that
// repository and the setup line a task on it would run now.
func (h *holding) boxMake(ctx context.Context, b domain.Box) (wire.BoxMake, error) {
	t := b.PromptTask(nil)
	acc := h.c.cfg.Access(t)
	acc.DeskToken, acc.TaskToken = "", ""
	im := h.c.cfg.Images
	m := wire.BoxMake{Fence: heldFence(b.Key), Proxies: acc, Images: &im}
	if b.Repo == (domain.Repo{}) {
		return m, nil
	}
	l := domain.Lock{Repos: lockRepos(t), Layout: domain.LayoutPerRepo}
	if err := h.lockVersions(ctx, t, &l); err != nil {
		return m, err
	}
	t.Lock = &l
	line, err := h.setupLine(ctx, t)
	m.Repo, m.Setup = wire.Repo{Host: string(b.Repo.Host), Path: string(b.Repo.Path)}, line
	m.Repos = []wire.RepoStart{{Repo: m.Repo}}
	m.Git = h.gitIdentityOf(ctx, t)
	return m, err
}

func (h *holding) dropHeld(ctx context.Context, b domain.Box) error {
	if err := call(ctx, h.link, wire.KindTaskStop, wire.TaskStop{Fence: heldFence(b.Key)}, nil); err != nil {
		return fmt.Errorf("stop deleted Box %s: %w", b.Key, err)
	}
	if err := h.c.cfg.Boxes.DeleteBox(ctx, b.Key); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err //nolint:wrapcheck // the store names the Box
	}
	return nil
}
