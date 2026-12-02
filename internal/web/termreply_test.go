package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/coder/websocket"
)

func TestATerminalsOwnRepliesAreNoTyping(t *testing.T) {
	replies := []string{
		"\x1b]10;rgb:efef/eaea/e2e2\x1b\\", "\x1b]11;rgb:1717/1414/1111\x07", "\x1b[?1;2c", "\x1b[>0;276;0c", "\x1b[O", "\x1b[I",
		"\x1b[12;40R", "\x1b[0n", "\x1b[?2004;2$y", "\x1b[?0u", "\x1bP>|xterm.js(6.0.0)\x1b\\", "\x1b[?1;2c\x1b[O\x1b[O",
	}
	for _, r := range replies {
		if !terminalReply([]byte(r)) {
			t.Errorf("%q is a terminal's reply, read as typing", r)
		}
	}
	keys := []string{"", "a", "ls\r", "\x03", "\x1b", "\x1b[A", "\x1bOA", "\x1b[15~", "\x1b[1;5C", "\x1b[?1;2cls\r", "\x1b[200~text\x1b[201~"}
	for _, k := range keys {
		if terminalReply([]byte(k)) {
			t.Errorf("%q is typing, read as a terminal's reply", k)
		}
	}
}

// A wheel over an agent that tracks the mouse sends mouse reports. They scroll the agent's view, so they reach the
// session, but a scroll is no typing and must not reopen a done task.
func TestAScrollReachesTheSessionWithoutReopeningTheTask(t *testing.T) {
	did := &steps{}
	s := &server{deps: Deps{Act: recordedSteer{s: did}}}
	var session bytes.Buffer
	steered := false
	scrolls := []string{"\x1b[<64;20;10M", "\x1b[<65;20;10M\x1b[<65;20;10M", "\x1b[<35;21;11M", "\x1b[M`5*"}
	for _, m := range scrolls {
		if err := s.pass(context.Background(), &session, "7", websocket.MessageBinary, []byte(m), &steered); err != nil {
			t.Fatal(err)
		}
	}
	if len(did.did) != 0 {
		t.Fatalf("scrolling did %q, want nothing", did.did)
	}
	if session.Len() == 0 {
		t.Fatal("the scroll never reached the session")
	}
	for _, k := range []string{"\x1b[<64;20;10Ma", "a"} {
		if err := s.pass(context.Background(), &session, "7", websocket.MessageBinary, []byte(k), &steered); err != nil {
			t.Fatal(err)
		}
	}
	if len(did.did) != 1 || did.did[0] != "reopen" {
		t.Fatalf("typing after the scroll did %q, want one reopen", did.did)
	}
}
