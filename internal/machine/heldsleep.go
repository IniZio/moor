package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// useEvery is how often a held Box's use is written while a person's bytes flow into it.
const useEvery = time.Minute

// ttyRead prints the newest input time of the terminals in a Box, in Unix seconds, and nothing when it has none. A
// terminal's access time moves when a program reads what a person typed into it, as w reads it for IDLE; stat reads it
// without moving it.
const ttyRead = "stat -c %X /dev/pts/[0-9]* 2>/dev/null | sort -n | tail -n 1"

// ttyWait is how long, in seconds, the sleeper waits for ttyRead.
const ttyWait = 10

// BoxUsed notes that a person used the held Box of key now, writing it at most once a useEvery per Box.
func (c *Control) BoxUsed(ctx context.Context, key domain.TaskID) {
	if c.cfg.Boxes == nil {
		return
	}
	now := c.cfg.Clock.Now()
	c.mu.Lock()
	if last, ok := c.used[key]; ok && now.Sub(last) < useEvery {
		c.mu.Unlock()
		return
	}
	if c.used == nil {
		c.used = map[domain.TaskID]time.Time{}
	}
	c.used[key] = now
	c.mu.Unlock()
	if err := c.cfg.Boxes.NoteBoxUse(ctx, key, now); err != nil && !errors.Is(err, domain.ErrNotFound) {
		c.cfg.Log.Warn("use of a held Box not noted", "box", key, "err", err)
	}
}

// SleepHeldBox puts by's Box ref to sleep, at once when this replica holds its host's link and else on that link's next
// pass. Its row notes the sleep as its owner's, so a reach into it does not wake it; one asleep already is only noted.
func (c *Control) SleepHeldBox(ctx context.Context, by domain.Person, ref string) error {
	b, err := c.ownBox(ctx, by, ref, domain.ActSleep)
	if err != nil {
		return err
	}
	if err := workedIn(b); err != nil {
		return fmt.Errorf("sleep Box %s: %w", b.Key, err)
	}
	if b.State == domain.HeldBoxAsleep && !b.ReachWakes() {
		return nil
	}
	if b.State != domain.HeldBoxRunning && b.State != domain.HeldBoxAsleep {
		return fmt.Errorf("sleep Box %s: %w", b.Key, domain.BoxRefusal(fmt.Sprintf("Box %s is %s and cannot sleep now.", b.Name, b.State)))
	}
	err = c.cfg.Boxes.MoveBox(ctx, b.Key, b.State, domain.HeldBoxAsleep, domain.SleptByHand, c.cfg.Clock.Now())
	if errors.Is(err, domain.ErrNotFound) {
		return c.SleepHeldBox(ctx, by, ref)
	}
	if err != nil {
		return fmt.Errorf("sleep Box %s: %w", b.Key, err)
	}
	if h, ok := c.held(b.Host); ok && b.State == domain.HeldBoxRunning {
		return h.sleepHeld(ctx, b.Key, false)
	}
	return nil
}

// StartHeldBox wakes by's Box ref as WakeBox does; only its owner may.
func (c *Control) StartHeldBox(ctx context.Context, by domain.Person, ref string) error {
	b, err := c.ownBox(ctx, by, ref, domain.ActStart)
	if err != nil {
		return err
	}
	return c.wake(ctx, b.Key, wakeStart)
}

func (c *Control) ownBox(ctx context.Context, by domain.Person, ref string, act domain.BoxAct) (domain.Box, error) {
	if c.cfg.Boxes == nil {
		return domain.Box{}, fmt.Errorf("%s Box %s: %w", act, ref, domain.ErrNotFound)
	}
	b, err := c.BoxOf(ctx, by, ref)
	if err != nil {
		return b, err
	}
	if b.State == domain.HeldBoxDeleted {
		return b, fmt.Errorf("%s Box %s: %w", act, ref, domain.ErrNotFound)
	}
	return b, b.Allows(by, act) //nolint:wrapcheck // its error is the sentence a person reads
}

// WakeBox wakes the asleep held Box of key when its host has a free slot, and refuses with a domain.BoxRefusal naming
// what holds the slots when it has none. Its row runs from then, so the Box holds its slot; this replica, when it holds
// the host's link, starts its containers before it answers, and else the link's next pass does. A start the host did not
// do puts the row back to sleep. WakeBox is a person's reach into the Box, by ssh or exec, which a Box its owner put to
// sleep refuses, naming the start that wakes it.
func (c *Control) WakeBox(ctx context.Context, key domain.TaskID) error {
	return c.wake(ctx, key, wakeReach)
}

// waker is what asks a wake: a person's reach into the Box, a start, or a task queued in the Box, whose pass kept the
// slot already.
type waker int

const (
	wakeReach waker = iota
	wakeStart
	wakeQueued
)

// wake is the one place every wake comes to.
func (c *Control) wake(ctx context.Context, key domain.TaskID, by waker) error {
	b, err := c.heldRow(ctx, key)
	if err != nil {
		return err
	}
	if b.State == domain.HeldBoxRunning {
		return nil
	}
	if b.State != domain.HeldBoxAsleep {
		return fmt.Errorf("wake Box %s: %w", key, domain.BoxRefusal(fmt.Sprintf("Box %s is %s and cannot be started now.", b.Name, b.State)))
	}
	if err := c.wakeRefusal(ctx, b, by); err != nil {
		return err
	}
	err = c.cfg.Boxes.MoveBox(ctx, key, domain.HeldBoxAsleep, domain.HeldBoxRunning, "", c.cfg.Clock.Now())
	if errors.Is(err, domain.ErrNotFound) {
		return c.wake(ctx, key, by)
	}
	if err != nil {
		return fmt.Errorf("wake Box %s: %w", key, err)
	}
	if h, ok := c.held(b.Host); ok {
		return h.startWoken(ctx, key)
	}
	return nil
}

// reachHeld makes reach into the Box name of id, and when the host finds a held Box asleep whose row runs, as a Start on
// a replica without the host's link leaves it until the link's next pass, has the host start it and makes reach once more.
// A held Box still asleep then is refused with the start that wakes it.
func reachHeld[T any](ctx context.Context, c *Control, id domain.TaskID, name domain.BoxName, reach func() (T, error)) (T, error) {
	out, err := reach()
	if !domain.IsHeldBox(id) || !asleep(err, name) {
		return out, err
	}
	b, rerr := c.heldRow(ctx, id)
	if rerr != nil {
		return out, err
	}
	if h, here := c.held(b.Host); here && b.State == domain.HeldBoxRunning && h.startHeld(ctx, id) == nil {
		if out, err = reach(); !asleep(err, name) {
			return out, err
		}
	}
	return out, fmt.Errorf("reach Box %s: %w", b.Key, &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("Box %s is asleep; moor box start %s wakes it.", b.Name, b.Name)})
}

func asleep(err error, name domain.BoxName) bool {
	var we *wire.Error
	return errors.As(err, &we) && we.Code == wire.CodeRefused && we.Msg == wire.BoxAsleep(string(name))
}

// startWoken is startHeld for a row wake just marked running, which it puts back to sleep when the host did not start
// the Box and gave no refusal, so the Box gives its slot back; a refusal put it to sleep with its reason already.
func (h *holding) startWoken(ctx context.Context, key domain.TaskID) error {
	err := h.startHeld(ctx, key)
	var refused domain.BoxRefusal
	if err == nil || errors.As(err, &refused) {
		return err
	}
	moved := h.c.cfg.Boxes.MoveBox(context.WithoutCancel(ctx), key, domain.HeldBoxRunning, domain.HeldBoxAsleep, "", h.c.cfg.Clock.Now())
	if moved != nil && !errors.Is(moved, domain.ErrNotFound) {
		return errors.Join(err, fmt.Errorf("put Box %s back to sleep: %w", key, moved))
	}
	return err
}

func (c *Control) heldRow(ctx context.Context, key domain.TaskID) (domain.Box, error) {
	if c.cfg.Boxes == nil {
		return domain.Box{}, fmt.Errorf("held Box %s: %w", key, domain.ErrNotFound)
	}
	b, err := c.cfg.Boxes.BoxByKey(ctx, key)
	if err != nil {
		return b, fmt.Errorf("held Box %s: %w", key, err)
	}
	return b, nil
}

// wakeRefusal is why b takes no wake by by now, a domain.BoxRefusal: a reach into a Box its owner put to sleep, or for
// all but a queued task, whose pass kept the slot, no room in the room of the host's last pass as the rows are now.
func (c *Control) wakeRefusal(ctx context.Context, b domain.Box, by waker) error {
	switch {
	case by == wakeReach && !b.ReachWakes():
		return fmt.Errorf("wake Box %s: %w", b.Key, domain.BoxRefusal(fmt.Sprintf("Box %s was put to sleep; moor box start %s wakes it.", b.Name, b.Name)))
	case by == wakeQueued:
		return nil
	}
	ms, err := c.cfg.Store.Machines(ctx)
	if err != nil {
		return fmt.Errorf("wake Box %s: %w", b.Key, err)
	}
	boxes, err := c.cfg.Boxes.AllBoxes(ctx)
	if err != nil {
		return fmt.Errorf("wake Box %s: %w", b.Key, err)
	}
	i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == b.Host })
	if i < 0 || ms[i].State(c.cfg.Clock.Now()) != domain.MachineLinked || ms[i].Room == nil {
		host := string(b.Host)
		if i >= 0 {
			host = cmp.Or(ms[i].Name, host)
		}
		return fmt.Errorf("wake Box %s: %w", b.Key, domain.BoxRefusal(fmt.Sprintf("Box %s cannot wake now, since its host %s is away.", b.Name, host)))
	}
	m := ms[i]
	if live := liveRoom(m.ID, *m.Room, boxes); live.Free <= 0 {
		return fmt.Errorf("wake Box %s: %w", b.Key, domain.BoxRefusal(fullHost("No free slot to wake Box "+string(b.Name)+".", cmp.Or(m.Name, string(m.ID)), live)))
	}
	return nil
}

// heldLock is the one lock of a held Box's containers on this link, which every sleep and start of them takes.
func (h *holding) heldLock(key domain.TaskID) func() {
	m := h.boxLock(boxKey{key, domain.MainBox})
	m.Lock()
	return m.Unlock
}

// sleepHeld pauses the held Box of key while its row is asleep, or, when idle, while its row runs and sleeps by now,
// which it then marks asleep. A row that moved on meanwhile is left to the next pass.
func (h *holding) sleepHeld(ctx context.Context, key domain.TaskID, idle bool) error {
	defer h.heldLock(key)()
	b, err := h.c.heldRow(ctx, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil
	case err != nil:
		return err
	case idle && !b.SleepsBy(h.c.cfg.Clock.Now()), !idle && b.State != domain.HeldBoxAsleep:
		return nil
	}
	if idle && h.typedSince(ctx, &b) {
		return nil
	}
	if err := call(ctx, h.link, wire.KindBoxSleep, wire.BoxSleep{Fence: heldFence(key)}, &wire.BoxSleepReply{}); err != nil {
		return fmt.Errorf("put Box %s to sleep: %w", key, err)
	}
	if idle {
		err = h.c.cfg.Boxes.MoveBox(ctx, key, domain.HeldBoxRunning, domain.HeldBoxAsleep, "", h.c.cfg.Clock.Now())
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("mark Box %s asleep: %w", key, err)
		}
		h.log.Info("put a held Box with no use to sleep", "box", key, "after", b.SleepAfter)
	}
	return nil
}

// typedSince says whether a person typed into a terminal in the held Box b since its last use, so it no longer sleeps by
// now, and records that typing as its use. A Box with no terminal, or whose host cannot tell, reads as not typed in.
func (h *holding) typedSince(ctx context.Context, b *domain.Box) bool {
	at, err := h.typedAt(ctx, b.Key)
	if err != nil {
		h.log.Warn("terminal input of a held Box not read", "box", b.Key, "err", err)
		return false
	}
	now := h.c.cfg.Clock.Now()
	if at.After(now) {
		at = now
	}
	if !at.After(b.UsedAt) {
		return false
	}
	b.UsedAt = at
	if b.SleepsBy(now) {
		return false
	}
	if err := h.c.cfg.Boxes.NoteBoxUse(ctx, b.Key, at); err != nil && !errors.Is(err, domain.ErrNotFound) {
		h.log.Warn("use of a held Box not noted", "box", b.Key, "err", err)
	}
	return true
}

// typedAt is when a person last typed into a terminal in the held Box of key, as ttyRead reads it, and zero when none
// is open.
func (h *holding) typedAt(ctx context.Context, key domain.TaskID) (time.Time, error) {
	f := heldFence(key)
	var started wire.BoxExecStarted
	if err := call(ctx, h.link, wire.KindBoxExec, wire.BoxExec{Fence: f, Command: ttyRead}, &started); err != nil {
		return time.Time{}, fmt.Errorf("read terminals of Box %s: %w", key, err)
	}
	var res wire.BoxExecResult
	if err := call(ctx, h.link, wire.KindBoxExecWait, wire.BoxExecWait{Fence: f, N: started.N, WaitSeconds: ttyWait}, &res); err != nil {
		return time.Time{}, fmt.Errorf("read terminals of Box %s: %w", key, err)
	}
	out := strings.TrimSpace(res.Head)
	if !res.Ended || out == "" {
		return time.Time{}, nil
	}
	secs, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("read terminals of Box %s: unreadable %q", key, out)
	}
	return time.Unix(secs, 0), nil
}

// startHeld starts the containers of the held Box of key while its row runs. A host that cannot start them puts the
// row back to sleep with its reason, so the person's next Start or ssh tries again.
func (h *holding) startHeld(ctx context.Context, key domain.TaskID) error {
	defer h.heldLock(key)()
	b, err := h.c.heldRow(ctx, key)
	if err != nil || b.State != domain.HeldBoxRunning {
		return err
	}
	err = call(ctx, h.link, wire.KindBoxStart, wire.BoxStart{Fence: heldFence(key)}, &wire.BoxStartReply{})
	var we *wire.Error
	switch {
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		reason, _ := failureOf(we.Msg)
		if err := h.c.cfg.Boxes.MoveBox(ctx, key, domain.HeldBoxRunning, domain.HeldBoxAsleep, reason, h.c.cfg.Clock.Now()); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("put Box %s back to sleep: %w", key, err)
		}
		return fmt.Errorf("start Box %s: %w", key, domain.BoxRefusal(fmt.Sprintf("Box %s could not wake: %s", b.Name, reason)))
	case err != nil:
		return fmt.Errorf("start Box %s: %w: %w", key, domain.ErrLinkMoving, err)
	}
	return nil
}
