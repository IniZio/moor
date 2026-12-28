package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxTermFrame bounds the bytes of one term.attach frame. The runner sends at most 8 KiB of terminal
// output in one, and a browser message is cut to it.
const MaxTermFrame = 64 << 10

// ErrTermFrame is a term.attach frame that is too big or of no known kind.
var ErrTermFrame = errors.New("wire: bad terminal frame")

// TermRead asks for the session's current screen as text, with lines of scrollback above it.
type TermRead struct {
	Task  string `json:"task"`
	Lines int    `json:"lines"`
}

type TermReadReply struct {
	Text string `json:"text"`
}

// TermSend types text into the session and presses enter.
type TermSend struct {
	Task string `json:"task"`
	Text string `json:"text"`
	// ID names a line a person typed, so a runner that holds it notes it by the id once it typed it in. A line sent
	// again with an id the runner holds or typed already is dropped.
	ID string `json:"id,omitempty"`
	// By is who wrote the line, so the runner marks the log's copy of it: moor itself, or the person whose line it
	// carries. A portal before it sends none, and the copy is not marked.
	By string `json:"by,omitempty"`
}

// KindTermTools says the task's MCP client listed the moor tools, so the runner types the prompt it holds.
const KindTermTools Kind = "term.tools"

// ProtoTypedPrompt is the first protocol that serves term.tools and reads TaskStart.TypePrompt.
const ProtoTypedPrompt = 9

// TermTools names the task whose MCP client listed the moor tools, and the launch of the harness it came from, as the
// launch's MCP URL names it.
type TermTools struct {
	Task   string `json:"task"`
	Launch string `json:"launch"`
}

// HeldLine is a line a person typed that the runner holds until the agent is ready. ID names it in the note the runner
// sends once it typed it in.
type HeldLine struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// TermSendReply answers a term.send. Held says the agent shows a dialog, so the runner keeps the line and types it once
// the agent is free. A runner before it answers an empty body, which reads as typed.
type TermSendReply struct {
	Held bool `json:"held,omitempty"`
	// Waits says what a held line waits for: domain.HeldStart while the agent is not up, domain.HeldScreen while it shows
	// a dialog or lines held before it wait. A runner before ProtoHeldLines sends none.
	Waits string `json:"waits,omitempty"`
}

// BoxShell opens a login shell in the launch's running Box Name, main when it names none, under a terminal of Cols by
// Rows. Closing the stream ends the shell. Name goes only to a peer of ProtoBoxShellName or newer.
type BoxShell struct {
	Fence
	Name string `json:"name,omitempty"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// The modes of a term.attach. An observer's keys and size never reach the session.
const (
	TermWrite   = "write"
	TermObserve = "observe"
)

// WriteTerm writes one term.attach frame, a kind, a 4-byte big-endian length and b, in one Write.
func WriteTerm(w io.Writer, kind TermFrame, b []byte) error {
	if len(b) > MaxTermFrame {
		return ErrTermFrame
	}
	buf := make([]byte, 5, 5+len(b))
	buf[0] = byte(kind)
	binary.BigEndian.PutUint32(buf[1:], uint32(len(b)))
	if _, err := w.Write(append(buf, b...)); err != nil {
		return fmt.Errorf("wire: write terminal frame: %w", err)
	}
	return nil
}

// ReadTerm reads one term.attach frame.
func ReadTerm(r io.Reader) (TermFrame, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, fmt.Errorf("wire: read terminal frame: %w", err)
	}
	kind, n := TermFrame(hdr[0]), binary.BigEndian.Uint32(hdr[1:])
	if kind < TermIn || kind > TermExit || n > MaxTermFrame {
		return 0, nil, ErrTermFrame
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, nil, fmt.Errorf("wire: read terminal frame: %w", err)
	}
	return kind, b, nil
}

// Size is the body of a resize frame: columns then rows, each 2 bytes big-endian.
type Size struct{ Cols, Rows uint16 }

func (s Size) Bytes() []byte {
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, s.Cols), s.Rows)
}

// SizeOf reads a resize frame's body. A zero dimension is refused.
func SizeOf(b []byte) (Size, error) {
	if len(b) != 4 {
		return Size{}, ErrTermFrame
	}
	s := Size{Cols: binary.BigEndian.Uint16(b), Rows: binary.BigEndian.Uint16(b[2:])}
	if s.Cols == 0 || s.Rows == 0 {
		return Size{}, ErrTermFrame
	}
	return s, nil
}
