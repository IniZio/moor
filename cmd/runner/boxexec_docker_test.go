package main

import (
	"os/exec"
	"testing"
	"time"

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
	type started struct {
		got wire.BoxExecStarted
		err error
	}
	both := make(chan started, 2)
	for _, command := range []string{"sh -c 'echo hi; exit 3'", "sleep 2; echo late"} {
		go func() {
			got, err := execIn(g, s, start, "", command)
			both <- started{got, err}
		}()
	}
	byN := map[int]wire.BoxExecStarted{}
	for range 2 {
		x := <-both
		if x.err != nil {
			t.Fatal(x.err)
		}
		byN[x.got.N] = x.got
	}
	if len(byN) != 2 {
		t.Fatalf("two execs at once took numbers %v, want two", byN)
	}
	var hi, late wire.BoxExecResult
	for _, st := range byN {
		got, err := waitExec(g.ctx, s, start, "", st.N, 30)
		if err != nil || !got.Ended {
			t.Fatalf("exec %d stands %+v, %v", st.N, got, err)
		}
		if got.Head == "hi\n" {
			hi = got
		} else {
			late = got
		}
	}
	if hi.ExitCode != 3 || late.ExitCode != 0 || late.Head != "late\n" {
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
