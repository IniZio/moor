package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultCPUEvery is how often the host's /proc/stat is read. A task start is held on the last interval, so it is
// short enough to follow a build that ends and long enough to average over a burst.
const defaultCPUEvery = 10 * time.Second

// cpuTimes is the aggregate cpu line of a /proc/stat, in jiffies, and the processors it has lines for. Nice time
// counts as free: moor's own make runs at nice 19 and yields to a task, so it is no pressure on one.
type cpuTimes struct {
	free, total uint64
	procs       int
}

func cpuTimesOf(stat string) (cpuTimes, error) {
	var t cpuTimes
	found := false
	for line := range strings.Lines(stat) {
		f := strings.Fields(line)
		switch {
		case len(f) > 0 && f[0] == "cpu":
			c, err := cpuLine(f[1:])
			if err != nil {
				return cpuTimes{}, err
			}
			t.free, t.total, found = c.free, c.total, true
		case len(f) > 0 && strings.HasPrefix(f[0], "cpu"):
			t.procs++
		}
	}
	if !found {
		return cpuTimes{}, errors.New("stat: no cpu line")
	}
	return t, nil
}

// cpuLine reads user nice system idle iowait irq softirq steal. Guest time is already in user, so it is left out.
func cpuLine(f []string) (cpuTimes, error) {
	if len(f) < 5 {
		return cpuTimes{}, errors.New("stat: short cpu line")
	}
	var v [8]uint64
	for i := range min(len(f), len(v)) {
		n, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return cpuTimes{}, fmt.Errorf("stat: %w", err)
		}
		v[i] = n
	}
	var total uint64
	for _, n := range v {
		total += n
	}
	return cpuTimes{free: v[1] + v[3] + v[4], total: total}, nil
}

// cpuWindow keeps the last two samples, so free answers for the last full interval, not for the host's whole life.
type cpuWindow struct {
	mu         sync.Mutex
	prev, last cpuTimes
	n          int
}

func (w *cpuWindow) add(t cpuTimes) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.prev, w.last = w.last, t
	w.n++
}

// free is the processors a task could get over the last interval, false until two samples exist or when no time
// passed or a counter went back.
func (w *cpuWindow) free() (float64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.n < 2 || w.last.total <= w.prev.total || w.last.free < w.prev.free {
		return 0, false
	}
	idle := float64(w.last.free-w.prev.free) / float64(w.last.total-w.prev.total)
	return min(idle, 1) * float64(w.last.procs), true
}

// sampleCPU reads the host's /proc/stat now and every interval until ctx ends. A host that has none, as a Mac has not,
// is read once and left, so its free processors stay not known.
func (r *Runner) sampleCPU(ctx context.Context) {
	read, every := r.cfg.CPUStat, r.cfg.CPUEvery
	if read == nil {
		read = hostCPUStat
	}
	if every == 0 {
		every = defaultCPUEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := r.sampleOnce(read); err != nil {
			r.cfg.Log.Info("processors not sampled", "err", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *Runner) sampleOnce(read func() (string, error)) error {
	stat, err := read()
	if err != nil {
		return err
	}
	t, err := cpuTimesOf(stat)
	if err != nil {
		return err
	}
	r.cpu.add(t)
	return nil
}

func hostCPUStat() (string, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return "", fmt.Errorf("read stat: %w", err)
	}
	return string(b), nil
}
