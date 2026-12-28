package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// asking is a person's task on r1 that asked and ended its turn, so it waits for a person with its slot.
func (k *keepRig) asking(id domain.TaskID) {
	k.t.Helper()
	ctx := context.Background()
	k.taskOn(id)
	if _, err := k.svc.Asked(ctx, id); err != nil {
		k.t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, id, task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}); err != nil {
		k.t.Fatal(err)
	}
}

func execLine(id, state string, code int) wire.TaskWatchLine {
	return wire.TaskWatchLine{Fence: wire.Fence{Task: id, Run: 1}, Part: wire.ExecPart, State: state, Code: code, Exec: &wire.WatchExec{Box: "main", N: 4}}
}

// The end of a command that outlived its call, heard while the agent is in no turn, is typed to the agent once in moor's
// words, by an id its runner types once, and a row says it went out. The same end heard again types nothing.
func TestACommandsEndIsTypedToAnIdleAgentOnce(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.link.typedAtOnce = true
	k.asking("t1")
	for _, l := range []wire.TaskWatchLine{execLine("t1", wire.ExecRunning, 0), execLine("t1", wire.ExecEnded, 1), execLine("t1", wire.ExecEnded, 1)} {
		k.h.line(ctx, l)
	}
	want := wire.TermSend{Task: "t1", Text: "moor: exec 4 in Box main ended with exit code 1. box_exec's wait returns its output.", ID: "exec-ended@1/main/4", By: string(domain.TypistMoor)}
	if len(k.link.sends) != 1 || k.link.sends[0] != want {
		t.Fatalf("sent %+v, want one line: %+v", k.link.sends, want)
	}
	n := 0
	for _, r := range k.mem.Events("t1") {
		if r.Kind == domain.KindNote && string(r.Data) == `{"text":"line out: exec-ended@1/main/4"}` {
			n++
		}
	}
	if n != 1 || len(k.load("t1").OwedCommands()) != 0 {
		t.Errorf("%d line-out rows and %d owed, want one row and none owed", n, len(k.load("t1").OwedCommands()))
	}
}

// When the link drops, each task of the machine whose command runs holds its slot no more, and a watch that opens again
// and says it runs holds it again.
func TestADroppedLinkLosesTheRunningCommands(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.asking("t1")
	k.h.line(ctx, execLine("t1", wire.ExecRunning, 0))
	if !k.load("t1").CommandRuns() {
		t.Fatal("a running exec line left no running command")
	}
	k.h.commandsLost(ctx)
	if k.load("t1").CommandRuns() {
		t.Fatal("a command still runs after its link dropped")
	}
	k.h.line(ctx, execLine("t1", wire.ExecRunning, 0))
	if !k.load("t1").CommandRuns() {
		t.Error("the watch said the command runs, and the task does not hold it")
	}
	if len(k.link.sends) != 0 {
		t.Errorf("a lost link typed %+v, want nothing", k.link.sends)
	}
}
