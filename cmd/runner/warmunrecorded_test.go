package main

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// unrecorded holds, per fake host, the known lists its RemoveUnrecorded was given and the states it answers gone.
var unrecorded = struct {
	mu    sync.Mutex
	asked map[*fakeHost][][]string
	gone  map[*fakeHost][]wire.WarmGone
}{asked: map[*fakeHost][][]string{}, gone: map[*fakeHost][]wire.WarmGone{}}

func (h *fakeHost) RemoveUnrecorded(_ context.Context, known []string) ([]wire.WarmGone, error) {
	unrecorded.mu.Lock()
	defer unrecorded.mu.Unlock()
	unrecorded.asked[h] = append(unrecorded.asked[h], slices.Clone(known))
	return unrecorded.gone[h], nil
}

func TestAWarmRemoveNamingTheKnownKeysHasTheHostRemoveTheOthersAndOneNamingNoneDoesNot(t *testing.T) {
	g := newRig(t)
	unrecorded.mu.Lock()
	unrecorded.gone[g.host] = []wire.WarmGone{{Key: "orphan", Image: "moor-warm:0rph4n", Volume: "moor-warm-0rph4n", ImageBytes: 3 << 30}}
	unrecorded.mu.Unlock()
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
	var plain, swept wire.WarmRemoveReply
	if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Keys: []string{"k1"}}, &plain); err != nil {
		t.Fatal(err)
	}
	none := []string{}
	if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Known: &none}, &swept); err != nil {
		t.Fatal(err)
	}
	known := []string{"k1", "k2"}
	if err := call(g.ctx, s, wire.KindWarmRemove, wire.WarmRemove{Known: &known}, &swept); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	assertUnrecorded(t, g.host, known, plain, swept, logs.String())
}

func assertUnrecorded(t *testing.T, h *fakeHost, known []string, plain, swept wire.WarmRemoveReply, log string) {
	t.Helper()
	unrecorded.mu.Lock()
	asked := unrecorded.asked[h]
	unrecorded.mu.Unlock()
	if len(asked) != 2 || len(asked[0]) != 0 || !slices.Equal(asked[1], known) {
		t.Errorf("the host was asked to remove unrecorded states with %v, want an empty list, then k1 and k2", asked)
	}
	if len(plain.Gone) != 0 || len(swept.Gone) != 1 || swept.Gone[0].Key != "orphan" {
		t.Errorf("answered %+v without known keys and %+v with them, want only the second to name orphan", plain, swept)
	}
	if !strings.Contains(log, "removed a warm state") || !strings.Contains(log, "image=moor-warm:0rph4n") {
		t.Errorf("the log lacks the unrecorded removal:\n%s", log)
	}
}
