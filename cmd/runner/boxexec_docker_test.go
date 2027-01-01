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
	k := realKill{t: t, g: g, s: s, start: start, box: boxes[0]}
	k.stopsTheWholeGroup()
	k.sendsKillToAnExecThatIgnoresTerm()
	k.refusesAGroupThatIsNotAPositiveInteger()
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}

func TestARealBoxExecIsGoneOnceItsBoxRestarted(t *testing.T) {
	g, s, start, prefix, stop := realBoxTask(t)
	defer stop()
	ex, err := execIn(g, s, start, "", "sleep 300")
	if err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	const wait = 30
	began := time.Now()
	got, err := waitExec(g.ctx, s, start, "", ex.N, wait)
	if err != nil || !got.Gone || got.Ended {
		t.Fatalf("a wait on an exec whose Box restarted answered %+v, %v, want it gone", got, err)
	}
	if took, bound := time.Since(began), wait*time.Second/3; took > bound {
		t.Fatalf("the wait on a gone exec took %v, want under %v of the %ds it asked for", took, bound, wait)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}

// TestARealBoxExecThatJustEndedIsNotGoneBeforeItsCodeIsWritten holds the wrapper between the command's end and its rc
// file: a FIFO in place of the file the wrapper writes the code to blocks it until a reader comes, and none does.
func TestARealBoxExecThatJustEndedIsNotGoneBeforeItsCodeIsWritten(t *testing.T) {
	g, s, start, prefix, stop := realBoxTask(t)
	defer stop()
	boxes := dockerLines(t, "ps", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.part=box")
	if len(boxes) != 1 {
		t.Fatalf("Boxes %v", boxes)
	}
	k := realKill{t: t, g: g, s: s, start: start, box: boxes[0]}
	ex := k.exec("until [ -e /tmp/exec-may-end ]; do sleep 0.1; done")
	group := strings.Fields(k.inBox("cat " + groupFile(ex)))
	if len(group) != 4 {
		t.Fatalf("exec %d records group %v, want its leader and its wrapper with their start times", ex.N, group)
	}
	k.inBox("mkfifo " + ex.RC + ".part && touch /tmp/exec-may-end && timeout 10 tail --pid=" + group[0] + " -f /dev/null")
	got, err := waitExec(g.ctx, s, start, "", ex.N, 0)
	if err != nil || got.Gone || got.Ended {
		t.Fatalf("a wait on an exec whose command ended and whose code is not yet written answered %+v, %v, want it running", got, err)
	}
	k.inBox("kill -KILL " + group[2])
	if got, err = waitExec(g.ctx, s, start, "", ex.N, 0); err != nil || !got.Gone || got.Ended {
		t.Fatalf("a wait once the wrapper died with no code written answered %+v, %v, want it gone", got, err)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}

// realKill kills execs in the main Box of a real task, and looks inside that Box, as the Box user, at what is left.
type realKill struct {
	t     *testing.T
	g     *rig
	s     *link.Session
	start wire.TaskStart
	box   string
}

func (k realKill) inBox(script string) string {
	k.t.Helper()
	out, err := exec.CommandContext(k.g.ctx, "docker", "exec", "-u", docker.DefaultBoxUID, k.box, "sh", "-c", script).CombinedOutput()
	if err != nil {
		k.t.Fatalf("in the Box, %q: %v: %s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (k realKill) exec(command string) wire.BoxExecStarted {
	k.t.Helper()
	ex, err := execIn(k.g, k.s, k.start, "", command)
	if err != nil {
		k.t.Fatal(err)
	}
	return ex
}

func groupFile(ex wire.BoxExecStarted) string { return strings.TrimSuffix(ex.RC, ".rc") + ".group" }

func (k realKill) stopsTheWholeGroup() {
	t := k.t
	ex := k.exec("sh -c 'sleep 300 & sleep 300'")
	pg := strings.Fields(k.inBox("cat " + groupFile(ex)))[0]
	sleepsOf := "pgrep -c -g " + pg + " -x sleep || true"
	if n := k.inBox(sleepsOf); n != "2" {
		t.Fatalf("exec %d's group %s runs %s sleeps before the kill, want 2", ex.N, pg, n)
	}
	got, err := killExec(k.g.ctx, k.s, k.start, "", ex.N)
	term := 128 + int(syscall.SIGTERM)
	if err != nil || !got.Ended || got.ExitCode != term {
		t.Fatalf("the kill answered %+v, %v, want ended with %d", got, err, term)
	}
	if n := k.inBox(sleepsOf); n != "0" {
		t.Errorf("exec %d's group %s still runs %s sleeps after the kill", ex.N, pg, n)
	}
	if left := k.inBox("pgrep -a -x sleep || true"); left != "" {
		t.Errorf("sleeps left in the Box after the kill: %s", left)
	}
	if rc := k.inBox("cat " + ex.RC); rc != fmt.Sprint(term) {
		t.Errorf("%s holds %q, want %d", ex.RC, rc, term)
	}
}

func (k realKill) sendsKillToAnExecThatIgnoresTerm() {
	ex := k.exec("trap '' TERM; sleep 300")
	kill := 128 + int(syscall.SIGKILL)
	if got, err := killExec(k.g.ctx, k.s, k.start, "", ex.N); err != nil || !got.Ended || got.ExitCode != kill {
		k.t.Fatalf("the kill of an exec that ignores SIGTERM answered %+v, %v, want ended with %d", got, err, kill)
	}
}

func (k realKill) refusesAGroupThatIsNotAPositiveInteger() {
	ex := k.exec("sleep 300")
	for _, bad := range []string{"-1 1", "0 1", "1-1 1", "-- 1"} {
		k.inBox("printf '%s\\n' '" + bad + "' >" + groupFile(ex))
		_, err := killExec(k.g.ctx, k.s, k.start, "", ex.N)
		var we *wire.Error
		if !errors.As(err, &we) || !strings.Contains(we.Msg, "not a positive integer") {
			k.t.Errorf("a kill of an exec whose group file holds %q answered %v, want it refused as not a positive integer", bad, err)
		}
	}
}
