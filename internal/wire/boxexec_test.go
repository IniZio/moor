package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestBoxExecMessagesRoundTrip(t *testing.T) {
	started := wire.BoxExecStarted{N: 2, Log: "/share/box/web/2.log", RC: "/share/box/web/2.rc"}
	cases := []struct {
		name   string
		msg    any
		fields string
	}{
		{"box.exec", wire.BoxExec{Fence: fence, Name: "web", Command: "make test"}, "command gen name run task"},
		{"box.exec with a token", wire.BoxExec{Fence: fence, Command: "make test", Token: "a1"}, "command gen run task token"},
		{"box.exec answer", started, "log n rc"},
		{"box.exec.wait", wire.BoxExecWait{Fence: fence, Name: "web", N: 2, WaitSeconds: 30}, "gen n name run task wait_seconds"},
		{"box.exec.kill", wire.BoxExecKill{Fence: fence, Name: "web", N: 2}, "gen n name run task"},
		{"box.exec.wait answer", wire.BoxExecResult{BoxExecStarted: started, Ended: true, ExitCode: 3, Head: "a", Tail: "z", Bytes: 1 << 20}, "bytes ended exit_code head log n rc tail"},
	}
	for _, c := range cases {
		data, err := json.Marshal(c.msg)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := fieldNames(t, data); got != c.fields {
			t.Errorf("%s: fields %q, want %q", c.name, got, c.fields)
		}
	}
}

func TestBoxExecIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoBoxExec != wire.ProtoNamedBox+1 || wire.Proto < wire.ProtoBoxExec {
		t.Fatalf("ProtoBoxExec %d, Proto %d: a runner that serves box.exec speaks ProtoBoxExec", wire.ProtoBoxExec, wire.Proto)
	}
}
