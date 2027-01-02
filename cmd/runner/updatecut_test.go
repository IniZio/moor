package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// gatedHost holds every boot until open is closed or the runner ends.
type gatedHost struct {
	*fakeHost
	open chan struct{}
}

func (h gatedHost) Up(ctx context.Context, b runner.Box) error {
	select {
	case <-h.open:
	case <-ctx.Done():
		return fmt.Errorf("gated host: %w", ctx.Err())
	}
	return h.fakeHost.Up(ctx, b)
}

func (h gatedHost) BuildWarm(ctx context.Context, b runner.WarmBuild) (runner.WarmBuilt, error) {
	select {
	case <-h.open:
	case <-ctx.Done():
		return runner.WarmBuilt{}, fmt.Errorf("gated host: %w", ctx.Err())
	}
	return h.fakeHost.BuildWarm(ctx, b)
}

// An update offered while a Box's setup line runs is taken at once. The line is neither done nor failed by the restart,
// and the start the portal asks again of the new build joins it and answers once it ends.
func TestAnUpdateDuringABoxSetupIsTakenAtOnceAndTheSetupFinishesAfterTheRestart(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	s, done := g.startUpdating(up, g.host)
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	cut := make(chan error, 1)
	go func() {
		_, err := askBox(g, s, start)
		cut <- err
	}()
	<-g.host.setupBegun
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); err != nil {
		t.Fatalf("an update during a Box's setup: %v", err)
	}
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
	if err := <-cut; err == nil {
		t.Fatal("the Box start the restart cut answered as done")
	}
	if n := g.host.ranSetups(); n != 0 {
		t.Fatalf("the setup line ended %d times across the restart, want it still running", n)
	}

	s, _ = g.startUpdating(up.as("1.0.0-nightly.2"), g.host)
	type answer struct {
		got wire.BoxStartReply
		err error
	}
	again := make(chan answer, 1)
	go func() {
		got, err := askBox(g, s, start)
		again <- answer{got, err}
	}()
	<-g.host.setupBegun
	close(g.host.setupGate)
	a := <-again
	if a.err != nil || a.got.SetupFailed != "" {
		t.Fatalf("the start asked again of the new build: %+v, %v", a.got, a.err)
	}
	if n := g.host.ranSetups(); n != 1 {
		t.Fatalf("the setup line ran %d times, want once", n)
	}
	g.portal.Drop()
}

// A machine whose warm build runs takes an update at once: the portal sends the build again on the next link.
func TestAnUpdateDuringAWarmBuildIsTakenAtOnce(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	h := gatedHost{fakeHost: g.host, open: make(chan struct{})}
	s, done := g.startUpdating(up, h)
	built := make(chan error, 1)
	go func() { built <- call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil) }()
	time.Sleep(100 * time.Millisecond)
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); err != nil {
		t.Fatalf("an update during a warm build: %v", err)
	}
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
	if err := <-built; err == nil {
		t.Fatal("the warm build the restart cut answered as done")
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.2" {
		t.Fatalf("the binary in place is %s", got)
	}
}

// A boot in flight when the welcome names a new build does not hold the update: the runner takes it before it serves
// the link, and the portal asks for the start again on the next one.
func TestABuildNamedInTheWelcomeDuringABootIsTakenAtOnce(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	h := gatedHost{fakeHost: g.host, open: make(chan struct{})}
	s, done := g.startUpdating(up, h)
	go func() { _ = call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil) }()
	time.Sleep(100 * time.Millisecond)

	g.portal.Offer(rel.update("1.0.0-nightly.2"))
	g.portal.Drop()
	select {
	case err := <-done:
		if !errors.Is(err, runner.ErrUpdated) {
			t.Fatalf("the old build ended with %v, want ErrUpdated", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runner kept its build while a boot was in flight")
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.2" {
		t.Fatalf("the binary in place is %s", got)
	}
}

// A Box start the restart for an update cuts is logged as cut, not as a failed op: the portal asks again on the next link.
func TestABoxStartCutByAnUpdateIsLoggedAsCutNotFailed(t *testing.T) {
	g := newRig(t)
	logged := &lockedLog{}
	g.log = slog.New(slog.NewTextHandler(logged, nil))
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	s, done := g.startUpdating(up, g.host)
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	cut := make(chan error, 1)
	go func() {
		_, err := askBox(g, s, start)
		cut <- err
	}()
	<-g.host.setupBegun
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); err != nil {
		t.Fatalf("an update during a Box's setup: %v", err)
	}
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
	if err := <-cut; err == nil {
		t.Fatal("the Box start the restart cut answered as done")
	}
	close(g.host.setupGate)
	failed, cutLines := boxStartLines(logged.String(), "op failed"), boxStartLines(logged.String(), "level=INFO msg=\"cut by the restart for an update")
	if failed != 0 || cutLines != 1 {
		t.Fatalf("the cut box.start logged %d failed and %d cut lines, want none failed and one cut:\n%s", failed, cutLines, logged)
	}
}

// boxStartLines counts the log lines of box.start ops that hold what.
func boxStartLines(logged, what string) int {
	n := 0
	for _, l := range strings.Split(logged, "\n") {
		if strings.Contains(l, "op="+string(wire.KindBoxStart)) && strings.Contains(l, what) {
			n++
		}
	}
	return n
}
