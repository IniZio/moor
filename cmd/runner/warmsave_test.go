package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

type warmSaves struct {
	saveBegun, saveGate chan struct{}
	checks              []runner.WarmCheck
	checkOut            wire.WarmCheckReply
	failCheck           string
}

func (h *fakeHost) SaveWarm(ctx context.Context, s wire.WarmSave) (wire.WarmState, error) {
	if h.saveBegun != nil {
		h.saveBegun <- struct{}{}
		select {
		case <-h.saveGate:
		case <-ctx.Done():
			return wire.WarmState{}, errors.New("signal: killed")
		}
	}
	return wire.WarmState{Key: s.Key, Image: "img", Volume: "vol"}, nil
}

func (h *fakeHost) CheckWarm(_ context.Context, c runner.WarmCheck) (wire.WarmCheckReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checks = append(h.checks, c)
	if h.failCheck != "" {
		return wire.WarmCheckReply{}, errors.New(h.failCheck)
	}
	return h.checkOut, nil
}

func savingTask(t *testing.T) (*rig, *link.Session, wire.TaskStart, func()) {
	t.Helper()
	g := newRig(t)
	s, stop := g.startFake()
	start := startMsg("t1", 1, 1)
	start.LazyBox = true
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		stop()
		t.Fatal(err)
	}
	return g, s, start, stop
}

func TestASaveSentAgainWaitsForTheOneUnderWayAndGetsItsState(t *testing.T) {
	g, s, start, stop := savingTask(t)
	defer stop()
	g.host.saveBegun, g.host.saveGate = make(chan struct{}, 2), make(chan struct{})
	type answer struct {
		got wire.WarmSaveReply
		err error
	}
	answers := make(chan answer, 2)
	save := func() {
		var a answer
		a.err = call(g.ctx, s, wire.KindWarmSave, wire.WarmSave{Fence: start.Fence, Key: "k1"}, &a.got)
		answers <- a
	}
	go save()
	<-g.host.saveBegun
	go save()
	select {
	case <-g.host.saveBegun:
		t.Fatal("a second save ran beside the first")
	case a := <-answers:
		t.Fatalf("a save answered %+v before it ended", a)
	default:
	}
	close(g.host.saveGate)
	for range 2 {
		if a := <-answers; a.err != nil || a.got.State.Image != "img" {
			t.Errorf("a save answered %+v", a)
		}
	}
}

func TestAStopOfTheTaskCutsItsSaveShortAsCancelled(t *testing.T) {
	g, s, start, stop := savingTask(t)
	defer stop()
	g.host.saveBegun, g.host.saveGate = make(chan struct{}, 1), make(chan struct{})
	errs := make(chan error, 1)
	go func() {
		errs <- call(g.ctx, s, wire.KindWarmSave, wire.WarmSave{Fence: start.Fence, Key: "k1"}, nil)
	}()
	<-g.host.saveBegun
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; !errors.Is(err, &wire.Error{Code: wire.CodeCancelled}) {
		t.Errorf("the save answered %v, want it cancelled", err)
	}
	if err := call(g.ctx, s, wire.KindWarmSave, wire.WarmSave{Fence: start.Fence, Key: "k1"}, nil); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Errorf("a save of a task the host let go answered %v", err)
	}
}

func TestACheckSentAgainAnswersTheSameAndRunsOnce(t *testing.T) {
	for name, c := range map[string]struct {
		out  wire.WarmCheckReply
		fail string
	}{
		"worked":           {out: wire.WarmCheckReply{Output: "all set"}},
		"setup failed":     {out: wire.WarmCheckReply{SetupFailed: "database exists"}},
		"it could not run": {fail: "no space left on device"},
	} {
		t.Run(name, func(t *testing.T) {
			checksOnce(t, c.out, c.fail)
		})
	}
}

func checksOnce(t *testing.T, out wire.WarmCheckReply, fail string) {
	t.Helper()
	g, s, start, stop := savingTask(t)
	defer stop()
	g.host.checkOut, g.host.failCheck = out, fail
	check := wire.WarmCheck{Fence: start.Fence, Key: "k1", Spec: wire.BoxSpec{Repo: start.Repo, Setup: "make setup", Dir: "shop-web"}}
	for range 2 {
		var got wire.WarmCheckReply
		err := call(g.ctx, s, wire.KindWarmCheck, check, &got)
		if got != out || (err == nil) != (fail == "") || err != nil && !strings.Contains(err.Error(), fail) {
			t.Errorf("answered %+v, %v", got, err)
		}
	}
	if n := len(g.host.checks); n != 1 || g.host.checks[0].URL != "https://github.com/example-org/shop-web.git" {
		t.Errorf("the host was asked %+v, want one check from the repository's clone URL", g.host.checks)
	}
}

func TestABoxThatWillBeSavedSaysSoAndItsStartNamesTheFilesPutBack(t *testing.T) {
	g, s, start, stop := savingTask(t)
	defer stop()
	g.host.putBack, g.host.setupOut = "moor: put back .env", "all set"
	lines := watch(t, g.ctx, s)
	spec := specOf(start)
	spec.Setup, spec.Save = "make setup", true
	var got wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: spec}, &got); err != nil || got.PutBack != g.host.putBack || got.SetupFailed != "" {
		t.Errorf("the start answered %+v, %v", got, err)
	}
	await(t, g.ctx, lines, "the setup note", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\nmoor: put back .env\nall set")))
	if up := g.host.upped[len(g.host.upped)-1]; !up.Save || !g.host.askedSetups()[0].Clean {
		t.Errorf("the host was not told of the save: %+v, %+v", up, g.host.askedSetups())
	}
}
