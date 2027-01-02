package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func execIn(g *rig, s *link.Session, start wire.TaskStart, name, command string) (wire.BoxExecStarted, error) {
	var got wire.BoxExecStarted
	err := call(g.ctx, s, wire.KindBoxExec, wire.BoxExec{Fence: start.Fence, Name: name, Command: command}, &got)
	return got, err
}

func waitExec(ctx context.Context, s *link.Session, start wire.TaskStart, name string, n, seconds int) (wire.BoxExecResult, error) {
	var got wire.BoxExecResult
	err := call(ctx, s, wire.KindBoxExecWait, wire.BoxExecWait{Fence: start.Fence, Name: name, N: n, WaitSeconds: seconds}, &got)
	return got, err
}

func killExec(ctx context.Context, s *link.Session, start wire.TaskStart, name string, n int) (wire.BoxExecResult, error) {
	var got wire.BoxExecResult
	err := call(ctx, s, wire.KindBoxExecKill, wire.BoxExecKill{Fence: start.Fence, Name: name, N: n}, &got)
	return got, err
}

func TestABoxExecAskedAgainWithItsTokenAnswersTheSameExec(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	ask := wire.BoxExec{Fence: start.Fence, Name: "web", Command: "make", Token: "0123456789abcdef0123456789abcdef"}
	for range 2 {
		var got wire.BoxExecStarted
		if err := call(g.ctx, s, wire.KindBoxExec, ask, &got); err != nil || got.N != 1 {
			t.Fatalf("the start answered %+v, %v, want exec 1", got, err)
		}
	}
	ask.Token = "../1"
	var refused *wire.Error
	if err := call(g.ctx, s, wire.KindBoxExec, ask, nil); !errors.As(err, &refused) || refused.Code != wire.CodeBadRequest {
		t.Errorf("a token that is no token gave %v, want a bad request", err)
	}
}

func TestAKillEndsARunningExecAndAWaitThenGivesTheCodeItRecorded(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make e2e"); err != nil {
		t.Fatal(err)
	}
	got, err := killExec(g.ctx, s, start, "web", 1)
	if err != nil || !got.Ended || got.ExitCode != 128+int(syscall.SIGTERM) || got.RC != "/share/box/web/1.rc" {
		t.Fatalf("the kill answered %+v, %v, want exec 1 ended with %d", got, err, 128+int(syscall.SIGTERM))
	}
	if sent := g.host.signalsOf("web", 1); len(sent) != 1 || sent[0] != syscall.SIGTERM {
		t.Fatalf("the host was sent %v, want one SIGTERM for a command that ended on it", sent)
	}
	after, err := waitExec(g.ctx, s, start, "web", 1, 0)
	if err != nil || !after.Ended || after.ExitCode != got.ExitCode {
		t.Fatalf("a wait after the kill answered %+v, %v", after, err)
	}
}

func TestAWaitAnswersHowLongTheCommandRanByItsOwnFiles(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make e2e"); err != nil {
		t.Fatal(err)
	}
	g.host.execOf("web", 1).ran = 337 * time.Second
	if got, err := waitExec(g.ctx, s, start, "web", 1, 0); err != nil || got.RanSeconds != 337 {
		t.Fatalf("a wait answered %+v, %v, want 337 seconds", got, err)
	}
}

func TestAnExecTheKernelStoppedForMemoryIsNotedOnItsTaskOnce(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	lines := watch(t, g.ctx, s)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "tail /dev/zero"); err != nil {
		t.Fatal(err)
	}
	g.host.stopExecForMemory("web", 1, 768<<20)
	for range 2 {
		if got, err := waitExec(g.ctx, s, start, "web", 1, 0); err != nil || got.Memory != 768<<20 {
			t.Fatalf("a wait answered %+v, %v", got, err)
		}
	}
	want := domain.NoteText(domain.PhaseOutOfMemory, "Box web command 1 stopped for memory; commands in this Box may use 768 MiB")
	await(t, g.ctx, lines, "the out of memory note", noteIs(start.Task, want))
}

func TestAKillOfAnEndedExecGivesItsResultAndSendsNoSignal(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "echo hi"); err != nil {
		t.Fatal(err)
	}
	g.host.endExec("web", 1, 0, []byte("hi\n"))
	got, err := killExec(g.ctx, s, start, "web", 1)
	if err != nil || !got.Ended || got.ExitCode != 0 || got.Head != "hi\n" {
		t.Fatalf("a kill of an ended exec answered %+v, %v, want its result", got, err)
	}
	if sent := g.host.signalsOf("web", 1); len(sent) != 0 {
		t.Fatalf("the host was sent %v for an exec that had ended", sent)
	}
}

func TestAWaitOnAnExecWhoseProcessesWentWithNoCodeAnswersGoneAtOnce(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make e2e"); err != nil {
		t.Fatal(err)
	}
	g.host.loseExec("web", 1)
	began := time.Now()
	got, err := waitExec(g.ctx, s, start, "web", 1, 600)
	if err != nil || !got.Gone || got.Ended {
		t.Fatalf("a wait on an exec whose Box restarted answered %+v, %v, want it gone and not ended", got, err)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the wait on a gone exec took %v, want it answered at once", took)
	}
}

func TestARunningOrEndedExecIsNotGone(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"make e2e", "make test", "echo hi"} {
		if _, err := execIn(g, s, start, "web", command); err != nil {
			t.Fatal(err)
		}
	}
	g.host.endExec("web", 3, 0, []byte("hi\n"))
	if running, err := waitExec(g.ctx, s, start, "web", 2, 0); err != nil || running.Gone || running.Ended {
		t.Fatalf("a wait on a running exec answered %+v, %v, want it running and not gone", running, err)
	}
	if ended, err := waitExec(g.ctx, s, start, "web", 3, 0); err != nil || ended.Gone || !ended.Ended {
		t.Fatalf("a wait on an ended exec answered %+v, %v, want it ended and not gone", ended, err)
	}
}

func TestAKillOfAGoneExecAnswersGoneWithNoSignalAndNoGraceWait(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make e2e"); err != nil {
		t.Fatal(err)
	}
	g.host.loseExec("web", 1)
	began := time.Now()
	got, err := killExec(g.ctx, s, start, "web", 1)
	if err != nil || !got.Gone || got.Ended {
		t.Fatalf("a kill of a gone exec answered %+v, %v, want it gone", got, err)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the kill of a gone exec took %v, want no grace wait", took)
	}
	if sent := g.host.signalsOf("web", 1); len(sent) != 0 {
		t.Fatalf("the host was sent %v for a gone exec", sent)
	}
}

func TestABoxExecAnswersAtOnceWithItsNumberAndTheFilesTheDeskReads(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	first, err := execIn(g, s, start, "web", "make test")
	if err != nil {
		t.Fatal(err)
	}
	want := wire.BoxExecStarted{N: 1, Log: "/share/box/web/1.log", RC: "/share/box/web/1.rc"}
	if first != want {
		t.Fatalf("box.exec answered %+v, want %+v", first, want)
	}
	if second, err := execIn(g, s, start, "web", "make lint"); err != nil || second.N != 2 {
		t.Fatalf("a second exec while the first runs answered %+v, %v, want number 2", second, err)
	}
	if got := g.host.commandOf("web", 1); got != "make test" {
		t.Fatalf("the Box ran %q", got)
	}
	got, err := waitExec(g.ctx, s, start, "web", 1, 0)
	if err != nil || got.Ended || got.BoxExecStarted != want {
		t.Fatalf("a wait of no time on a running exec answered %+v, %v, want it still running", got, err)
	}
}

func TestTheMainBoxExecsUnderItsName(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askBox(g, s, start); err != nil {
		t.Fatal(err)
	}
	got, err := execIn(g, s, start, "", "true")
	if err != nil || got.Log != "/share/box/main/1.log" {
		t.Fatalf("an exec in the main Box answered %+v, %v", got, err)
	}
}

func TestAWaitGivesTheExitCodeAndTheHeadAndTailOfALongOutput(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make build"); err != nil {
		t.Fatal(err)
	}
	out := bytes.Repeat([]byte("x"), 1<<20)
	copy(out, "first line\n")
	copy(out[len(out)-10:], "last line\n")
	g.host.endExec("web", 1, 2, out)
	got, err := waitExec(g.ctx, s, start, "web", 1, 30)
	if err != nil || !got.Ended || got.ExitCode != 2 || got.Bytes != 1<<20 {
		t.Fatalf("the wait answered ended %v, code %d, %d bytes, %v", got.Ended, got.ExitCode, got.Bytes, err)
	}
	if len(got.Head) != wire.ExecHead || !strings.HasPrefix(got.Head, "first line\n") {
		t.Errorf("head is %d bytes starting %.20q, want the first %d bytes", len(got.Head), got.Head, wire.ExecHead)
	}
	if len(got.Tail) != wire.ExecTail || !strings.HasSuffix(got.Tail, "last line\n") {
		t.Errorf("tail is %d bytes, want the last %d bytes", len(got.Tail), wire.ExecTail)
	}
}

func TestAShortOutputComesWholeInTheHead(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "echo hi"); err != nil {
		t.Fatal(err)
	}
	g.host.endExec("web", 1, 0, []byte("hi\n"))
	got, err := waitExec(g.ctx, s, start, "web", 1, 30)
	if err != nil || !got.Ended || got.Head != "hi\n" || got.Tail != "" || got.Bytes != 3 {
		t.Fatalf("the wait answered %+v, %v", got, err)
	}
}

func TestAnExecOutlivesTheRunnerThatWaitedForIt(t *testing.T) {
	g, s, start, stop := namedTask(t)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := execIn(g, s, start, "web", "make e2e"); err != nil {
		t.Fatal(err)
	}
	cut := make(chan error, 1)
	go func() {
		_, err := waitExec(g.ctx, s, start, "web", 1, 600)
		cut <- err
	}()
	stop()
	if err := <-cut; err == nil {
		t.Fatal("a wait cut by the runner's end answered")
	}
	g.host.endExec("web", 1, 0, []byte("ok\n"))
	s, stop = g.startFake()
	defer stop()
	got, err := waitExec(g.ctx, s, start, "web", 1, 30)
	if err != nil || !got.Ended || got.Head != "ok\n" {
		t.Fatalf("after the caller gave up the exec stands %+v, %v, want it ended with its output", got, err)
	}
}

func TestABoxExecIsRefusedForABoxTheTaskNeverMadeOrThatIsStopped(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	refused := func(what, want string, err error) {
		t.Helper()
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeRefused || !strings.Contains(we.Msg, want) {
			t.Errorf("%s answered %v, want refused saying %q", what, err, want)
		}
	}
	_, err := execIn(g, s, start, "api", "true")
	refused("an exec in Box api the task never made", "no Box api", err)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	_, err = killExec(g.ctx, s, start, "api", 1)
	refused("a kill in Box api the task never made", "no Box api", err)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	_, err = waitExec(g.ctx, s, start, "web", 4, 1)
	refused("a wait on exec 4 never started", "no exec 4", err)
	_, err = killExec(g.ctx, s, start, "web", 4)
	refused("a kill of exec 4 never started", "no exec 4", err)
	other := start
	other.Gen++
	_, err = killExec(g.ctx, s, other, "web", 1)
	refused("a kill under another launch's fence", "does not run this launch", err)
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: "web"}, nil); err != nil {
		t.Fatal(err)
	}
	_, err = execIn(g, s, start, "web", "true")
	refused("an exec in stopped Box web", "Box web is stopped", err)
	_, err = killExec(g.ctx, s, start, "web", 1)
	refused("a kill in stopped Box web", "Box web is stopped", err)
	if n := len(g.host.execs); n != 0 {
		t.Fatalf("the host started execs in %d Boxes, want none", n)
	}
}
