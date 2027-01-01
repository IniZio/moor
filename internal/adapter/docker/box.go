package docker

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// StopBox stops the task's Box n, which ends its processes and its inner Docker and keeps its filesystem and volumes.
// A Box asleep is woken first, so its processes get the stop as a running Box's do. A Box that is not running, or a task the
// host does not have, is left as it is.
func (d *Docker) StopBox(ctx context.Context, k Key, n domain.BoxName) error {
	c, ok, err := d.box(ctx, k, n)
	if err != nil || !ok || !c.alive() {
		return err
	}
	if err := d.unpauseAll(ctx, []Container{c}); err != nil {
		return err
	}
	_, err = d.run(ctx, "stop", c.Name)
	return err
}

// StartBox starts the stopped Box n and returns once it answers exec as Up's probe asks, and says what it did: the Box ran
// already, was stopped, or was asleep and woke. A wake is an unpause and the swap limit put back; its processes never
// stopped, so hosts, the uid and the probe are left alone. Docker writes /etc/hosts again at each start, so a start writes
// hosts again too. A start whose memory guard is off tells note why, as Up does; note may be nil.
func (d *Docker) StartBox(ctx context.Context, k Key, n domain.BoxName, hosts []domain.EtcHost, note func(phase, detail string)) (domain.BoxStart, error) {
	c, ok, err := d.box(ctx, k, n)
	switch {
	case err != nil:
		return domain.BoxWasRunning, err
	case !ok:
		return domain.BoxWasRunning, fmt.Errorf("%w: %s has no Box %s", ErrNotUp, k.Task, n)
	case c.State == statePaused:
		return domain.BoxWokeFromSleep, d.wake(ctx, c.Name)
	case c.Running:
		return domain.BoxWasRunning, nil
	}
	if _, err := d.run(ctx, "start", c.Name); err != nil {
		return domain.BoxWasRunning, err
	}
	if err := d.ownUID(ctx, c.Name); err != nil {
		return domain.BoxWasRunning, err
	}
	if err := d.giveToAgent(ctx, c.Name, hosts); err != nil {
		return domain.BoxWasRunning, err
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := d.waitPart(ctx, c.Name, d.probe(Box)); err != nil {
		return domain.BoxStartedFromStop, err
	}
	if g := d.guardBox(ctx, c.Name); !g.On && note != nil {
		note(domain.PhaseMemory, g.Note())
	}
	return domain.BoxStartedFromStop, nil
}

// ErrOldUID says a Box was made when Boxes ran as another uid: its files are that uid's, so it cannot start again.
var ErrOldUID = errors.New("docker: the Box was made before Boxes ran as the uid they run as now")

// ownUID stops the Box again when its user is not d.uid(), so a wake of a Box made before the uid changed fails at once
// with the reason, not after the ready wait.
func (d *Docker) ownUID(ctx context.Context, name string) error {
	out, err := d.run(ctx, "exec", name, "id", "-u")
	if err != nil {
		return err
	}
	if uid := strings.TrimSpace(out); uid != d.uid() {
		_, _ = d.run(ctx, "stop", name)
		return fmt.Errorf("%w: it runs as uid %s and its files are that uid's, so it cannot start again; close it and start the task for a new Box", ErrOldUID, uid)
	}
	return nil
}

func (d *Docker) box(ctx context.Context, k Key, n domain.BoxName) (Container, bool, error) {
	if err := checkTask(k.Task); err != nil {
		return Container{}, false, err
	}
	have, err := d.taskContainers(ctx, k.Task)
	if err != nil {
		return Container{}, false, err
	}
	if cur, ok := newest(have); ok && cur.Newer(k) {
		return Container{}, false, fmt.Errorf("%w: the Box of %+v, the host has %+v", ErrStale, k, cur)
	}
	i := slices.IndexFunc(have, func(c Container) bool { return c.Part == boxPart(n) })
	if i < 0 {
		return Container{}, false, nil
	}
	return have[i], true, nil
}

var ErrTooManyBoxes = errors.New("docker: no inner address left for another Box")

const mainHost = 10

// boxHost is the last byte of the inner address of the Box n. The relay answers a Box's name only in .10 to .13,
// so the addresses are fixed: main at .10, and another Box at the one its earlier container had, when no other Box
// took it since, or else the first free one. taken are the addresses of the task's other Boxes.
func boxHost(n domain.BoxName, own string, taken []string) (byte, error) {
	if n == domain.MainBox {
		return mainHost, nil
	}
	used := map[byte]bool{}
	for _, a := range taken {
		used[lastByte(a)] = true
	}
	if h := lastByte(own); h > mainHost && h < mainHost+domain.MaxBoxes && !used[h] {
		return h, nil
	}
	for h := byte(mainHost + 1); h < mainHost+domain.MaxBoxes; h++ {
		if !used[h] {
			return h, nil
		}
	}
	return 0, fmt.Errorf("%w: this task already has %d Boxes", ErrTooManyBoxes, domain.MaxBoxes)
}

func lastByte(addr string) byte {
	a, err := netip.ParseAddr(addr)
	if err != nil || !a.Is4() {
		return 0
	}
	return a.As4()[3]
}

// boxAddr is the inner address the Box n is created at, read from the task's containers.
func (d *Docker) boxAddr(ctx context.Context, l layout, n domain.BoxName) (string, error) {
	have, err := d.taskContainers(ctx, l.spec.Key.Task)
	if err != nil {
		return "", err
	}
	var own string
	var taken []string
	for _, c := range have {
		switch {
		case c.Part == boxPart(n):
			own = c.Addr
		case isBox(c.Part):
			taken = append(taken, c.Addr)
		}
	}
	h, err := boxHost(n, own, taken)
	if err != nil {
		return "", err
	}
	return l.innerIP(h), nil
}
