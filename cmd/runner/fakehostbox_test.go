package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) StopBox(_ context.Context, f wire.Fence, name domain.BoxName) error {
	_, err := h.setBox(f, name, "exited")
	return err
}

func (h *fakeHost) StartBox(_ context.Context, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost, note func(phase, detail string)) (domain.BoxStart, error) {
	woke := h.partState(f.Task, name.Part()) == "paused"
	started, err := h.setBox(f, name, "running")
	switch {
	case woke && started:
		return domain.BoxWokeFromSleep, err
	case started:
		h.mu.Lock()
		h.hostsAtStart = append(h.hostsAtStart, hosts)
		h.mu.Unlock()
		note(domain.PhaseMemory, wakeGuardOff)
		return domain.BoxStartedFromStop, err
	}
	return domain.BoxWasRunning, err
}

var fakeSlept = runner.Slept{Memory: 24 << 20, Swap: 333 << 20}

func (h *fakeHost) SleepBox(_ context.Context, f wire.Fence, name domain.BoxName) (runner.Slept, error) {
	if _, err := h.setBox(f, name, "paused"); err != nil {
		return runner.Slept{}, err
	}
	h.mu.Lock()
	h.sleeps = append(h.sleeps, name)
	h.mu.Unlock()
	return fakeSlept, nil
}

func (h *fakeHost) slept() []domain.BoxName {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sleeps)
}

func (h *fakeHost) partState(task, part string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.tasks[task].Parts {
		if p.Name == part {
			return p.State
		}
	}
	return ""
}

// wakeGuardOff is the row every start of a stopped Box tells on the fake host.
const wakeGuardOff = "off on this machine, as the fake host has no memory groups. A command that runs out of memory may stop the whole Box"

// hostsWritten are the hosts each start of a stopped Box was given, in order.
func (h *fakeHost) hostsWritten() [][]wire.EtcHost {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.hostsAtStart)
}

func (h *fakeHost) setBox(f wire.Fence, name domain.BoxName, state string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held, ok := h.tasks[f.Task]
	if !ok {
		return false, errors.New("fake host: no such task")
	}
	held.Parts = slices.Clone(held.Parts)
	h.tasks[held.Fence.Task] = held
	for i, p := range held.Parts {
		if p.Name == name.Part() && p.State != state {
			held.Parts[i].State = state
			h.flips++
			return true, nil
		}
	}
	return false, nil
}

func (h *fakeHost) boxFlips() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.flips
}

const fakeTip = fakeCommit + "0123456789abcdef01234567"

func fakeHit() domain.GitCacheUse {
	return domain.NewGitCacheHit(domain.GitCacheFacts{Branch: "main", Tip: fakeTip, FillSeconds: 0.3, Packs: 1, SizeBytes: 84_000_000, FirstFillSeconds: 802})
}

func fakeFirstFill() domain.GitCacheUse {
	return domain.NewGitCacheFilled(domain.GitCacheFacts{Branch: "main", Tip: fakeTip, FillSeconds: 802, FillBytes: 81_700_000})
}

func fakeMirrorCheckout() domain.MirrorCheckout {
	return domain.MirrorCheckout{Seconds: 2.1, FetchedBytes: 137_000, MirrorPath: domain.MirrorMount(shopRepo)}
}

func (h *fakeHost) FillGitCache(ctx context.Context, f runner.GitCacheFill) (domain.GitCacheUse, error) {
	h.mu.Lock()
	h.fills = append(h.fills, f)
	h.mu.Unlock()
	if h.fillBegun != nil {
		h.fillBegun <- struct{}{}
	}
	if h.fillGate != nil {
		select {
		case <-h.fillGate:
		case <-ctx.Done():
			return domain.NewGitCacheNotUsed(ctx.Err().Error()), nil
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.failFill != "":
		return domain.GitCacheUse{}, fmt.Errorf("fake host: %s", h.failFill)
	case h.fillUse != (domain.GitCacheUse{}):
		return h.fillUse, nil
	case !h.filled:
		h.filled = true
		return fakeFirstFill(), nil
	}
	return fakeHit(), nil
}

func (h *fakeHost) RemoveGitCache(_ context.Context, repos []domain.Repo) (runner.GitCacheRemoval, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mirrorsGone = append(h.mirrorsGone, repos)
	var out runner.GitCacheRemoval
	for _, r := range repos {
		if slices.Contains(h.mirrorsBusy, r) {
			out.Busy = append(out.Busy, r)
		} else {
			out.Gone = append(out.Gone, r)
		}
	}
	return out, nil
}

func (h *fakeHost) askedFills() []runner.GitCacheFill {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.fills)
}

func (h *fakeHost) removedMirrors() [][]domain.Repo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.mirrorsGone)
}
