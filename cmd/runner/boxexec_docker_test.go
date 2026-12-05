package main

import (
	"os/exec"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/wire"
)

func TestARealBoxExecWritesItsLogAndExitCodeForTheDesk(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	start := h.start
	start.LazyBox = true
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start)}, nil); err != nil {
		t.Fatal(err)
	}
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
