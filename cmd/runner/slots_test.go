package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func required(extra ...string) []string {
	return append([]string{"-portal", "wss://portal.invalid/runner/link", "-id", "r1", "-key", "seed"}, extra...)
}

func TestTheSlotsFlagIsTheSlotsTheStatusReplyGives(t *testing.T) {
	o, err := parse(required("-slots", "3"))
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t)
	r := runner.New(o.config(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}))
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	defer func() { cancel(); <-done }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Slots != 3 {
		t.Fatalf("status of a runner started with -slots 3: %+v, %v", st, err)
	}
}

func TestSlotsBelowOneAreRefused(t *testing.T) {
	for _, n := range []string{"0", "-2"} {
		if _, err := parse(required("-slots", n)); err == nil || !strings.Contains(err.Error(), "-slots") {
			t.Errorf("-slots %s: %v, want an error naming -slots", n, err)
		}
	}
}

func TestAJoinedServiceRunsWithTheSlotsJoinWasGiven(t *testing.T) {
	o, err := parseJoin(append(required("-slots", "3"), "-token", "tok"))
	if err != nil {
		t.Fatal(err)
	}
	u, err := unitFor("/usr/local/bin/moor-runner", o.options)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(u.argv, "-slots"); i < 0 || i+1 >= len(u.argv) || u.argv[i+1] != "3" {
		t.Fatalf("the service runs %v, want -slots 3 in it", u.argv)
	}
	if _, err := parseJoin(append(required("-slots", "0"), "-token", "tok")); err == nil {
		t.Fatal("join took -slots 0")
	}
}
