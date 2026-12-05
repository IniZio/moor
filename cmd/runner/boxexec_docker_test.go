package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/wire"
)

// realBoxTask starts a task with its main Box running on a real host.
func realBoxTask(t *testing.T) (*rig, *link.Session, wire.TaskStart, string, func()) {
	t.Helper()
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	start := h.start
	start.LazyBox = true
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		stop()
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start)}, nil); err != nil {
		stop()
		t.Fatal(err)
	}
	return g, s, start, prefix, stop
}

func TestARealBoxExecWritesItsLogAndExitCodeForTheDesk(t *testing.T) {
	g, s, start, prefix, stop := realBoxTask(t)
	defer stop()
	hi, late := execTwoAtOnce(t, g, s, start, "sh -c 'echo hi; exit 3'", "sleep 2; echo late")
	if hi.ExitCode != 3 || hi.Head != "hi\n" || late.ExitCode != 0 || late.Head != "late\n" {
		t.Fatalf("the execs ended %+v and %+v, want hi with 3 and late with 0", hi, late)
	}
	desk := dockerLines(t, "ps", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.part=desk")
	if len(desk) != 1 {
		t.Fatalf("desks %v", desk)
	}
	for path, want := range map[string]string{hi.Log: "hi\n", hi.RC: "3\n"} {
		out, err := exec.CommandContext(g.ctx, "docker", "exec", desk[0], "cat", path).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("the desk reads %s as %q, %v, want %q", path, out, err, want)
		}
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}

// execTwoAtOnce starts both commands in the main Box at the same time and gives how each ended.
func execTwoAtOnce(t *testing.T, g *rig, s *link.Session, start wire.TaskStart, first, second string) (wire.BoxExecResult, wire.BoxExecResult) {
	t.Helper()
	type started struct {
		got wire.BoxExecStarted
		err error
	}
	commands := []string{first, second}
	both := make([]chan started, len(commands))
	for i, command := range commands {
		both[i] = make(chan started, 1)
		go func() {
			got, err := execIn(g, s, start, "", command)
			both[i] <- started{got, err}
		}()
	}
	var out [2]wire.BoxExecResult
	for i, ch := range both {
		x := <-ch
		if x.err != nil {
			t.Fatal(x.err)
		}
		got, err := waitExec(g.ctx, s, start, "", x.got.N, 30)
		if err != nil || !got.Ended {
			t.Fatalf("exec %d stands %+v, %v", x.got.N, got, err)
		}
		out[i] = got
	}
	if out[0].N == out[1].N {
		t.Fatalf("two execs at once both took number %d", out[0].N)
	}
	return out[0], out[1]
}

func TestARealBoxExecKillStopsEveryProcessTheExecStarted(t *testing.T) {
	g, s, start, prefix, stop := realBoxTask(t)
	defer stop()
	boxes := dockerLines(t, "ps", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.part=box")
	if len(boxes) != 1 {
		t.Fatalf("Boxes %v", boxes)
	}
	inBox := func(script string) string {
		t.Helper()
		out, err := exec.CommandContext(g.ctx, "docker", "exec", "-u", docker.BoxUID, boxes[0], "sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("in the Box, %q: %v: %s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	ex, err := execIn(g, s, start, "", "sh -c 'sleep 300 & sleep 300'")
	if err != nil {
		t.Fatal(err)
	}
	group := strings.TrimSuffix(ex.RC, ".rc") + ".group"
	pg := strings.Fields(inBox("cat " + group))[0]
	sleepsOf := "pgrep -c -g " + pg + " -x sleep || true"
	if n := inBox(sleepsOf); n != "2" {
		t.Fatalf("exec %d's group %s runs %s sleeps before the kill, want 2", ex.N, pg, n)
	}
	got, err := killExec(g.ctx, s, start, "", ex.N)
	term := 128 + int(syscall.SIGTERM)
	if err != nil || !got.Ended || got.ExitCode != term {
		t.Fatalf("the kill answered %+v, %v, want ended with %d", got, err, term)
	}
	if n := inBox(sleepsOf); n != "0" {
		t.Errorf("exec %d's group %s still runs %s sleeps after the kill", ex.N, pg, n)
	}
	if left := inBox("pgrep -a -x sleep || true"); left != "" {
		t.Errorf("sleeps left in the Box after the kill: %s", left)
	}
	if rc := inBox("cat " + ex.RC); rc != fmt.Sprint(term) {
		t.Errorf("%s holds %q, want %d", ex.RC, rc, term)
	}

	stubborn, err := execIn(g, s, start, "", "trap '' TERM; sleep 300")
	if err != nil {
		t.Fatal(err)
	}
	kill := 128 + int(syscall.SIGKILL)
	if got, err := killExec(g.ctx, s, start, "", stubborn.N); err != nil || !got.Ended || got.ExitCode != kill {
		t.Fatalf("the kill of an exec that ignores SIGTERM answered %+v, %v, want ended with %d", got, err, kill)
	}

	forged, err := execIn(g, s, start, "", "sleep 300")
	if err != nil {
		t.Fatal(err)
	}
	forgedGroup := strings.TrimSuffix(forged.RC, ".rc") + ".group"
	for _, bad := range []string{"-1 1", "0 1", "1-1 1", "-- 1"} {
		inBox("printf '%s\\n' '" + bad + "' >" + forgedGroup)
		_, err := killExec(g.ctx, s, start, "", forged.N)
		var we *wire.Error
		if !errors.As(err, &we) || !strings.Contains(we.Msg, "not a positive integer") {
			t.Errorf("a kill of an exec whose group file holds %q answered %v, want it refused as not a positive integer", bad, err)
		}
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}
