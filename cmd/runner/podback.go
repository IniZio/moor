package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// podWanted on a claim is up from moor's creation of its pod until moor deletes it; an older runner's claim has none.
const (
	podWanted = "moor.pod"
	podUp     = "up"
	podDown   = "down"
)

// taken says the cluster took a pod moor wants, as a node drain deletes it or a kubelet eviction fails it.
func (s podState) taken() bool {
	return s.pvc != nil && s.pvc.Labels[podWanted] == podUp && (s.pod == nil || s.pod.Phase == "Failed")
}

// partRestarting is Docker's word for a part on its way back, on which no tick of the portal acts.
const partRestarting = "restarting"

func (s podState) listed(state string) runner.Held {
	f, _ := s.fence()
	h := runner.Held{Fence: f}
	for _, part := range (docker.Task{Key: keyOf(f)}).Missing() {
		h.Parts = append(h.Parts, runner.Part{Name: string(part), State: state})
	}
	return h
}

func (p *podHost) markUp(ctx context.Context, st podState, name string) error {
	if st.pod != nil || st.pvc != nil && st.pvc.Labels[podWanted] == podUp {
		return nil
	}
	if err := p.k.Label(ctx, "pvc", name, map[string]string{podWanted: podUp}); err != nil {
		return fmt.Errorf("mark the claim: %w", err)
	}
	return nil
}

func (p *podHost) markDown(ctx context.Context, st podState, name string) error {
	if st.pvc == nil {
		return nil
	}
	if err := p.k.Label(ctx, "pvc", name, map[string]string{podWanted: podDown}); err != nil {
		return fmt.Errorf("mark the claim: %w", err)
	}
	return nil
}

func (p *podHost) comingBack(st podState, task string) bool {
	if st.taken() {
		p.bringBack(st)
	}
	return p.bringing(task)
}

// TellNotes gives the host the runner's way to tell a note of a launch outside any call.
func (p *podHost) TellNotes(tell func(f wire.Fence, phase, detail string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tell = tell
}

func (p *podHost) bringing(task string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.back[task]
}

// bringBack runs recreate once at a time per task; List shows its parts restarting meanwhile, so no tick fails it.
func (p *podHost) bringBack(st podState) {
	f, _ := st.fence()
	p.mu.Lock()
	if p.back[f.Task] {
		p.mu.Unlock()
		return
	}
	p.back[f.Task] = true
	p.mu.Unlock()
	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.back, f.Task)
			p.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*podReadyWait)
		defer cancel()
		if err := p.recreate(ctx, st, f); err != nil {
			slog.Warn("a pod the cluster took was not made again", "task", f.Task, "err", err)
		}
	}()
}

// recreate makes the pod again and starts a held Box's parts as a wake does; a desk is left to the portal's revive.
func (p *podHost) recreate(ctx context.Context, st podState, f wire.Fence) error {
	p.drop(f.Task)
	if st.pod != nil {
		if err := p.k.Delete(ctx, "pod", st.pod.Name); err != nil {
			return fmt.Errorf("delete the failed pod: %w", err)
		}
	}
	if err := p.ensure(ctx, f, nil); err != nil {
		return err
	}
	if detail, ok := p.woke(ctx, p.spec(f).Name()); ok {
		detail = ranOutOfMemory(st, detail)
		slog.Info("made again a pod the cluster took", "task", f.Task, "moved", detail)
		p.told(f, domain.PhaseMoved, detail)
	}
	d, err := p.docker(ctx, f.Task)
	if err != nil {
		return err
	}
	held, err := d.List(ctx)
	if err != nil {
		return fmt.Errorf("list: %w", inPod(err))
	}
	if slices.ContainsFunc(held, func(h runner.Held) bool { return h.Fence.Task == f.Task && hasDesk(h) }) {
		return nil
	}
	if _, err := d.StartBox(ctx, f, domain.MainBox, nil, func(phase, detail string) { p.told(f, phase, detail) }); err != nil {
		return fmt.Errorf("start the Box: %w", inPod(err))
	}
	return inPod(p.revive(ctx, d, f, domain.MainBox, nil))
}

// ranOutOfMemory says why the processes restarted when the cluster's pod was killed for memory and its wake file gave no
// other reason.
func ranOutOfMemory(st podState, detail string) string {
	if st.pod != nil && st.pod.Killed == "OOMKilled" && detail == domain.MovedDetail(false, "") {
		return domain.MovedDetail(false, "the pod ran out of memory")
	}
	return detail
}

func hasDesk(h runner.Held) bool {
	return slices.ContainsFunc(h.Parts, func(part runner.Part) bool { return part.Name == string(docker.Desk) && part.State != runner.Missing })
}

func (p *podHost) told(f wire.Fence, phase, detail string) {
	p.mu.Lock()
	tell := p.tell
	p.mu.Unlock()
	if tell != nil {
		tell(f, phase, detail)
	}
}

const wakeFile = "/var/lib/moor/wake.json"

// woke is the PhaseMoved detail from the wake file moor-vmhost writes; a boxhost pod writes none and keeps no process.
func (p *podHost) woke(ctx context.Context, name string) (string, bool) {
	out, err := p.k.Exec(ctx, name, "cat", wakeFile)
	if err != nil {
		if strings.Contains(err.Error(), "No such file") {
			return domain.MovedDetail(false, ""), true
		}
		slog.Warn("the wake file was not read", "pod", name, "err", err)
		return "", false
	}
	var w struct {
		Restored bool   `json:"restored"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &w); err != nil {
		slog.Warn("the wake file was not read", "pod", name, "err", err)
		return "", false
	}
	return domain.MovedDetail(w.Restored, w.Reason), true
}
