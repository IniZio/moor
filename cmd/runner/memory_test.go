package main

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// hostMemAvailable is MemAvailable from the host's /proc/meminfo, in bytes.
func hostMemAvailable(t *testing.T) uint64 {
	t.Helper()
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		t.Skip("no /proc/meminfo here:", err)
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "MemAvailable:"); ok {
			kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return kb << 10
		}
	}
	t.Fatal("no MemAvailable line")
	return 0
}

func TestTheReportReplyGivesTheHostsAvailableMemory(t *testing.T) {
	o, err := parse(required())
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
	var rep wire.RunnerReportReply
	if err := call(g.ctx, s, wire.KindRunnerReport, wire.RunnerReport{}, &rep); err != nil {
		t.Fatal(err)
	}
	host := hostMemAvailable(t)
	if d := int64(rep.MemAvailable) - int64(host); rep.MemAvailable == 0 || d > 1<<30 || d < -(1<<30) {
		t.Fatalf("the runner says %d bytes available, the host %d", rep.MemAvailable, host)
	}
}
