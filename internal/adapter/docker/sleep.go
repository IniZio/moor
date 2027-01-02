package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// statePaused is checked before Running: Docker says a paused container runs too.
const statePaused = "paused"

func (c Container) alive() bool { return c.Running || c.State == statePaused }

// Slept is what a sleeping Box still holds, in bytes, in memory and in swap.
type Slept struct{ Memory, Swap uint64 }

const (
	sleepName = "-sleep-"
	sleepWait = 2 * time.Minute
)

// SleepBox allows the running Box n swap as much as its memory, pauses it, and has a throwaway container of the Box's
// own image write its memory.current to the cgroup's memory.reclaim. It gives what the Box still holds. A Box asleep
// already is only read. When the helper fails the Box stays paused with its memory in place, and the error says why.
func (d *Docker) SleepBox(ctx context.Context, k Key, n domain.BoxName) (Slept, error) {
	c, ok, err := d.box(ctx, k, n)
	switch {
	case err != nil:
		return Slept{}, err
	case !ok:
		return Slept{}, fmt.Errorf("%w: %s has no Box %s", ErrNotUp, k.Task, n)
	case !c.alive():
		return Slept{}, fmt.Errorf("%w: Box %s of %s is %s, and only a running Box sleeps", ErrNotUp, n, k.Task, c.State)
	}
	in, err := d.inspectOne(ctx, c.Name)
	if err != nil {
		return Slept{}, err
	}
	dir, err := d.cgroupDir(ctx, in.ID)
	if err != nil {
		return Slept{}, err
	}
	reclaim := c.State != statePaused
	if reclaim {
		if err := d.pause(ctx, c.Name, in); err != nil {
			return Slept{}, err
		}
	}
	return d.heldBy(ctx, in, dir, reclaim)
}

func (d *Docker) pause(ctx context.Context, name string, in inspected) error {
	if m := in.HostConfig.Memory; m > 0 {
		if _, err := d.run(ctx, "update", "--memory-swap", strconv.FormatInt(2*m, 10), name); err != nil {
			return err
		}
	}
	if _, err := d.run(ctx, "pause", name); err != nil {
		return errors.Join(err, d.limitSwap(context.WithoutCancel(ctx), name, in))
	}
	return nil
}

// limitSwap gives the Box no swap beyond its memory, as it is made.
func (d *Docker) limitSwap(ctx context.Context, name string, in inspected) error {
	m := in.HostConfig.Memory
	if m <= 0 {
		return nil
	}
	_, err := d.run(ctx, "update", "--memory-swap", strconv.FormatInt(m, 10), name)
	return err
}

func (d *Docker) wake(ctx context.Context, name string) error {
	in, err := d.inspectOne(ctx, name)
	if err != nil {
		return err
	}
	if _, err := d.run(ctx, "unpause", name); err != nil {
		return err
	}
	return d.limitSwap(ctx, name, in)
}

func (d *Docker) inspectOne(ctx context.Context, name string) (inspected, error) {
	got, err := d.inspect(ctx, "container", []string{name})
	if err != nil {
		return inspected{}, err
	}
	if len(got) != 1 {
		return inspected{}, fmt.Errorf("docker: %s is gone", name)
	}
	return got[0], nil
}

// cgroupDir places the container's cgroup folder by the driver Docker runs with. A host that is not on cgroup v2 with
// the systemd or cgroupfs driver is refused: memory.reclaim is a v2 file.
func (d *Docker) cgroupDir(ctx context.Context, id string) (string, error) {
	out, err := d.run(ctx, "info", "--format", "{{.CgroupDriver}} {{.CgroupVersion}}")
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return "", fmt.Errorf("docker info gives the cgroup driver and version as %q", strings.TrimSpace(out))
	}
	if f[1] != "2" {
		return "", fmt.Errorf("docker: a Box cannot sleep here: Docker uses cgroup version %s, and memory.reclaim is a version 2 file", f[1])
	}
	var dirs []string
	switch f[0] {
	case "systemd":
		dirs = []string{"/sys/fs/cgroup/moor.slice/" + BoxSlice + "/docker-" + id + ".scope", "/sys/fs/cgroup/system.slice/docker-" + id + ".scope"}
	case "cgroupfs":
		dirs = []string{"/sys/fs/cgroup/docker/" + id}
	default:
		return "", fmt.Errorf("docker: a Box cannot sleep here: Docker uses the cgroup driver %q, and only systemd and cgroupfs are placed", f[0])
	}
	for _, dir := range dirs {
		if _, err = os.Stat(dir); err == nil {
			return dir, nil
		}
	}
	return "", fmt.Errorf("docker: a Box cannot sleep here: its cgroup folder: %w", err)
}

// reclaimScript asks memory.reclaim for all of memory.current when RECLAIM is 1, then prints what the Box holds. dd names
// the write's error, which a shell's echo may not.
const reclaimScript = `cd /cg || exit 1
if [ "$RECLAIM" = 1 ]; then
	err=$(printf '%s' "$(cat memory.current)" | dd of=memory.reclaim status=none 2>&1)
	echo "write $? $err" | tr '\n' ' '; echo
fi
echo "held $(cat memory.current) $(cat memory.swap.current)"`

func (d *Docker) heldBy(ctx context.Context, in inspected, dir string, reclaim bool) (Slept, error) {
	ctx, cancel := context.WithTimeout(ctx, sleepWait)
	defer cancel()
	name := d.cfg.Prefix + sleepName + randomHex()
	defer func() { _, _ = d.run(context.WithoutCancel(ctx), "rm", "-f", name) }()
	args := append([]string{"run", "--rm", "--name", name}, d.extraLabels()...)
	do := "0"
	if reclaim {
		do = "1"
	}
	args = append(args, "--network", "none", "--user", "root", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--entrypoint", "sh", "-e", "RECLAIM="+do, "-v", dir+":/cg", in.Config.Image, "-c", reclaimScript)
	out, err := d.run(ctx, args...)
	if err != nil {
		return Slept{}, fmt.Errorf("docker: the Box is paused, but its memory was not pushed out: %w", err)
	}
	held, writeErr := parseHeld(out)
	if held == (Slept{}) && writeErr == nil {
		return Slept{}, fmt.Errorf("docker: the Box is paused, but its helper told no memory: %q", strings.TrimSpace(out))
	}
	return held, writeErr
}

// parseHeld reads the helper's lines. A write that failed with "try again" is a reclaim that left memory in place, no error.
func parseHeld(out string) (Slept, error) {
	var held Slept
	var err error
	for l := range strings.Lines(out) {
		f := strings.Fields(l)
		switch {
		case len(f) == 3 && f[0] == "held":
			held.Memory, _ = strconv.ParseUint(f[1], 10, 64)
			held.Swap, _ = strconv.ParseUint(f[2], 10, 64)
		case len(f) >= 2 && f[0] == "write" && f[1] != "0":
			why := strings.Join(f[2:], " ")
			if low := strings.ToLower(why); !strings.Contains(low, "try again") && !strings.Contains(low, "temporarily unavailable") {
				err = fmt.Errorf("docker: the Box is paused, but its memory.reclaim refused the write: %s", why)
			}
		}
	}
	return held, err
}

func (d *Docker) unpauseAll(ctx context.Context, have []Container) error {
	for _, c := range have {
		if c.State == statePaused {
			if err := d.wake(ctx, c.Name); err != nil {
				return err
			}
		}
	}
	return nil
}
