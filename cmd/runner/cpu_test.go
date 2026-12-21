package main

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// busyHost is a /proc/stat of 4 processors that spends each read as 400 jiffies, 100 of them idle: one processor free.
func busyHost() func() (string, error) {
	var n atomic.Int64
	return func() (string, error) {
		i := n.Add(1)
		s := fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\n", 300*i, 100*i)
		for c := range 4 {
			s += fmt.Sprintf("cpu%d 1 1 1 1 1 0 0 0 0 0\n", c)
		}
		return s, nil
	}
}

func reportWith(t *testing.T, every time.Duration) func() wire.RunnerReportReply {
	t.Helper()
	o, err := parse(required())
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t)
	cfg := o.config(g.portal.Agent(), g.host, sessions{connect: g.desks.connect})
	cfg.CPUStat, cfg.CPUEvery = busyHost(), every
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return func() wire.RunnerReportReply {
		var rep wire.RunnerReportReply
		if err := call(g.ctx, s, wire.KindRunnerReport, wire.RunnerReport{}, &rep); err != nil {
			t.Fatal(err)
		}
		return rep
	}
}

func TestTheReportReplyHasNoFreeProcessorsBeforeTwoSamples(t *testing.T) {
	report := reportWith(t, time.Hour)
	if rep := report(); rep.CPUFree != nil {
		t.Fatalf("the runner says %v processors free after one sample, want not known", *rep.CPUFree)
	}
}

func TestTheReportReplyGivesTheProcessorsFreeOverTheLastInterval(t *testing.T) {
	report := reportWith(t, 5*time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if rep := report(); rep.CPUFree != nil {
			if d := *rep.CPUFree - 1; d > 1e-9 || d < -1e-9 {
				t.Fatalf("the runner says %v processors free, want 1", *rep.CPUFree)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the runner never knew its free processors")
}
