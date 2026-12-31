package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) RemoveWarm(_ context.Context, keys []string) (wire.WarmRemoveReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removes = append(h.removes, keys)
	if h.failRemove != "" {
		return h.removed, errors.New(h.failRemove)
	}
	return h.removed, nil
}

func (h *fakeHost) askedRemovals() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.removes)
}

func TestAWarmRemoveGivesTheHostTheKeysAnswersWhatWentAndLogsEachRemovalWithItsSize(t *testing.T) {
	g := newRig(t)
	g.host.removed = wire.WarmRemoveReply{
		Gone: []wire.WarmGone{{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", ImageBytes: 5 << 30, VolumeBytes: 2 << 30}},
		Busy: []string{"k2"}, Leftovers: []string{"volume moor-warm-aa11"},
	}
	var logs lockedBuffer
	cfg := runnerConfig(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}, "")
	cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got wire.WarmRemoveReply
	if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Keys: []string{"k1", "k2"}}, &got); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	if asked := g.host.askedRemovals(); len(asked) != 1 || !slices.Equal(asked[0], []string{"k1", "k2"}) {
		t.Errorf("the host was asked %v", asked)
	}
	if len(got.Gone) != 1 || got.Gone[0].Key != "k1" || !slices.Equal(got.Busy, []string{"k2"}) || !slices.Equal(got.Leftovers, []string{"volume moor-warm-aa11"}) {
		t.Errorf("the answer is %+v, want the host's", got)
	}
	log := logs.String()
	for _, want := range []string{"removed a warm state", "image=moor-warm:3f9a2c", "image_bytes=5368709120", "volume_bytes=2147483648", "removed what a warm build left", "volume moor-warm-aa11"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

func TestAWarmStateABoxStillRunsFromIsLoggedOncePerLink(t *testing.T) {
	g := newRig(t)
	g.host.removed = wire.WarmRemoveReply{Busy: []string{"k2"}}
	var logs lockedBuffer
	cfg := runnerConfig(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}, "")
	cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Keys: []string{"k2"}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	if n := strings.Count(logs.String(), "kept a warm state a Box still runs from"); n != 1 {
		t.Errorf("the kept state was logged %d times, want once:\n%s", n, logs.String())
	}
}

func TestAWarmRemoveThatFailedForOneKeyStillAnswersWhatWentAndLogsTheFailure(t *testing.T) {
	g := newRig(t)
	g.host.removed = wire.WarmRemoveReply{Gone: []wire.WarmGone{{Key: "k1"}, {Key: "k3"}}, Failed: []string{"k2"}}
	g.host.failRemove = "remove the warm state k2: docker ps: signal: killed"
	var logs lockedBuffer
	cfg := runnerConfig(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}, "")
	cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got wire.WarmRemoveReply
	if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Keys: []string{"k1", "k2", "k3"}}, &got); err != nil {
		t.Fatalf("the removal answered %v, want what went", err)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatalf("a start after a failed removal: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	if len(got.Gone) != 2 || !slices.Equal(got.Failed, []string{"k2"}) {
		t.Errorf("the answer is %+v, want k1 and k3 gone and k2 failed", got)
	}
	if !strings.Contains(logs.String(), g.host.failRemove) {
		t.Errorf("the log lacks the failure:\n%s", logs.String())
	}
}
