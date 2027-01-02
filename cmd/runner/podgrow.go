package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/domain"
)

const (
	diskEvery = 20 * time.Second
	// diskLook bounds one look at a pod's disk, and the listing before it.
	diskLook = 15 * time.Second
	// diskRetry is how long a refused grow waits before it is asked again, as a quota may have been raised.
	diskRetry = 10 * time.Minute
)

type diskFlags struct{ below, step, max string }

// limits reads the flags against -pod-storage, the size a claim starts at. Its zero value turns growing off.
func (d diskFlags) limits(start string) (diskLimits, error) {
	var l diskLimits
	var from int64
	for _, f := range []struct {
		name, value string
		to          *int64
	}{{"-pod-storage", start, &from}, {"-pod-storage-max", d.max, &l.max}, {"-disk-step", d.step, &l.step}, {"-disk-grow-below", d.below, &l.below}} {
		n, err := kube.Bytes(f.value)
		if err != nil {
			return diskLimits{}, fmt.Errorf("%s: %w", f.name, err)
		}
		*f.to = n
	}
	switch {
	case l.max == from:
		return diskLimits{}, nil
	case l.max < from:
		return diskLimits{}, fmt.Errorf("-pod-storage-max %s is less than -pod-storage %s", d.max, start)
	case l.step < l.max/10:
		return diskLimits{}, fmt.Errorf("-disk-step %s: want at least a tenth of -pod-storage-max %s", d.step, d.max)
	case l.below <= 0 || l.below >= min(l.step, from):
		return diskLimits{}, fmt.Errorf("-disk-grow-below %s: want more than 0 and less than both -disk-step %s and -pod-storage %s", d.below, d.step, start)
	}
	return l, nil
}

type diskLimits struct{ below, step, max int64 }

type diskMove int

const (
	diskNothing diskMove = iota
	diskWait             // a grow is in flight
	diskAtCap
	diskGrow
)

// decide says what to do about a claim of requested and capacity bytes whose guest has a root filesystem of size with
// free left, and for diskGrow the size to ask for.
func (l diskLimits) decide(requested, capacity, size, free int64) (diskMove, int64) {
	switch {
	case requested <= 0 || capacity <= 0:
		return diskNothing, 0
	case capacity < requested || guestBehind(capacity, size):
		return diskWait, 0
	case free >= l.below:
		return diskNothing, 0
	case requested >= l.max:
		return diskAtCap, 0
	}
	return diskGrow, min(requested+l.step, l.max)
}

// guestBehind says the guest's filesystem has not grown after its claim did. vmhost's 5% margin and ext4's own tables
// leave a grown guest 86 to 93% of its claim, and a step of at least a tenth puts one not grown under 84%.
func guestBehind(capacity, size int64) bool { return size < capacity/100*85 }

// diskWatch grows the disks of a host's vm pods.
type diskWatch struct {
	p      *podHost
	limits diskLimits
	wg     sync.WaitGroup

	mu    sync.Mutex
	disks map[string]*podDisk // by task
}

// podDisk is what the watch knows of one task's disk. busy is under diskWatch.mu, and the rest belongs to the look that
// set it.
type podDisk struct {
	busy      bool
	growing   bool
	blind     bool   // the pod's vmhost did not tell its disk, which is logged once
	said      string // the last note told
	askAfter  time.Time
	lookEnded time.Time
}

func (p *podHost) growDisks(ctx context.Context, l diskLimits) {
	w := &diskWatch{p: p, limits: l, disks: map[string]*podDisk{}}
	for t := time.NewTicker(diskEvery); ; {
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			w.tick(ctx)
		}
	}
}

// tick starts a look at each pod that is up and has none under way, and waits for none of them.
func (w *diskWatch) tick(ctx context.Context) {
	listedFrom := time.Now()
	listing, cancel := context.WithTimeout(ctx, diskLook)
	defer cancel()
	all, _, err := w.p.states(listing, "moor.product="+w.p.prefix)
	if err != nil {
		slog.Warn("the disks of the pods were not checked", "err", err)
		return
	}
	w.forget(all)
	for task, st := range all {
		if !st.ready() || st.pod.Labels[kube.DiskLabel] == "" || st.pvc == nil || st.pvc.Labels[podWanted] == podDown {
			continue
		}
		d, free := w.take(task, listedFrom)
		if !free {
			continue
		}
		w.wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, diskLook)
			defer cancel()
			w.look(ctx, st, d)
			w.mu.Lock()
			d.busy, d.lookEnded = false, time.Now()
			w.mu.Unlock()
		})
	}
}

func (w *diskWatch) forget(held map[string]podState) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for task, d := range w.disks {
		if _, ok := held[task]; !ok && !d.busy {
			delete(w.disks, task)
		}
	}
}

func (w *diskWatch) take(task string, listedFrom time.Time) (*podDisk, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.disks[task]
	if d == nil {
		d = &podDisk{}
		w.disks[task] = d
	}
	if d.busy || d.lookEnded.After(listedFrom) {
		return d, false
	}
	d.busy = true
	return d, true
}

func (w *diskWatch) look(ctx context.Context, st podState, d *podDisk) {
	size, free, err := w.p.guestDisk(ctx, st.pod.Name)
	if err != nil {
		if !d.blind {
			slog.Warn("a pod does not tell its disk, so it does not grow", "pod", st.pod.Name, "err", err)
		}
		d.blind = true
		return
	}
	d.blind = false
	move, to := w.limits.decide(st.pvc.Requested, st.pvc.Capacity, size, free)
	if move == diskWait {
		d.growing = true
		if why := st.pvc.ResizeFailed; why != "" {
			w.say(st, d, domain.DiskRefused(st.pvc.Requested, why))
		}
		return
	}
	if d.growing {
		d.growing = false
		w.say(st, d, domain.DiskGrew(st.pvc.Capacity))
	}
	switch move {
	case diskAtCap:
		w.say(st, d, domain.DiskFull(st.pvc.Capacity, w.limits.below))
	case diskGrow:
		w.grow(ctx, st, d, to)
	case diskNothing, diskWait:
	}
}

func (w *diskWatch) grow(ctx context.Context, st podState, d *podDisk, to int64) {
	if time.Now().Before(d.askAfter) {
		return
	}
	err := w.p.k.ExpandClaim(ctx, st.pvc.Name, to)
	if err == nil {
		d.growing = true
		slog.Info("asked for a larger disk", "claim", st.pvc.Name, "bytes", to)
		return
	}
	slog.Warn("a disk was not grown", "claim", st.pvc.Name, "bytes", to, "err", err)
	if why, refused := kube.Refusal(err); refused {
		d.askAfter = time.Now().Add(diskRetry)
		w.say(st, d, domain.DiskRefused(to, why))
	}
}

// say tells the note unless it is the last one told.
func (w *diskWatch) say(st podState, d *podDisk, detail string) {
	if d.said == detail {
		return
	}
	d.said = detail
	f, _ := st.fence()
	w.p.told(f, domain.PhaseDisk, detail)
}

// guestDisk is the size of the guest's root filesystem and the bytes free in it, as the pod's vmhost tells them.
func (p *podHost) guestDisk(ctx context.Context, pod string) (size, free int64, err error) {
	out, err := p.k.Exec(ctx, pod, "moor-vmhost", "disk")
	if err != nil {
		return 0, 0, fmt.Errorf("ask the pod's disk: %w", err)
	}
	var d struct {
		Size int64  `json:"size"`
		Free *int64 `json:"free"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		return 0, 0, fmt.Errorf("moor-vmhost disk: %w", err)
	}
	if d.Size <= 0 || d.Free == nil {
		return 0, 0, fmt.Errorf("moor-vmhost disk: no size or free space in %q", out)
	}
	return d.Size, *d.Free, nil
}
