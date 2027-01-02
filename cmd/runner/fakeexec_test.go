package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// Shell gives an echoing terminal, kept in shells with the Box's name as its command.
func (h *fakeHost) Shell(ctx context.Context, task string, box domain.BoxName, s wire.Size) (runner.TTY, error) {
	return h.shells.attach(ctx, task, s, string(box))
}

// fakeExec is a command the fake host runs until the test ends it.
type fakeExec struct {
	command string
	dir     string
	token   string
	out     []byte
	state   domain.ExecState
	code    int
	signals []syscall.Signal
	// stubborn is a command a signal does not stop.
	stubborn bool
	// memory is what the kernel let the command use when it stopped it for memory.
	memory int64
	// ran is how long the command ran by its files' times.
	ran time.Duration
}

func (h *fakeHost) StartExec(_ context.Context, _ string, box domain.BoxName, dir, command, token string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.execs == nil {
		h.execs = map[domain.BoxName][]*fakeExec{}
	}
	if i := slices.IndexFunc(h.execs[box], func(e *fakeExec) bool { return token != "" && e.token == token }); i >= 0 {
		return i + 1, nil
	}
	h.execs[box] = append(h.execs[box], &fakeExec{command: command, dir: dir, token: token, state: domain.ExecRunning})
	return len(h.execs[box]), nil
}

func (h *fakeHost) execOf(box domain.BoxName, n int) *fakeExec {
	if n < 1 || n > len(h.execs[box]) {
		return nil
	}
	return h.execs[box][n-1]
}

func (h *fakeHost) LookExec(_ context.Context, _ string, box domain.BoxName, n int) (runner.ExecLook, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.execLooks++
	e := h.execOf(box, n)
	if e == nil {
		return runner.ExecLook{}, nil
	}
	return runner.ExecLook{State: e.state, Code: e.code, Bytes: int64(len(e.out)), Memory: e.memory, Ran: e.ran}, nil
}

func (h *fakeHost) ReadExec(_ context.Context, _ string, box domain.BoxName, n int, off, size int64) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.execOf(box, n)
	if e == nil {
		return "", fmt.Errorf("fake host: no exec %d", n)
	}
	end := min(off+size, int64(len(e.out)))
	return string(e.out[min(off, end):end]), nil
}

// SignalExec ends a running exec as a shell reports a command the signal killed.
func (h *fakeHost) SignalExec(_ context.Context, _ string, box domain.BoxName, n int, sig syscall.Signal) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.execOf(box, n)
	if e == nil {
		return fmt.Errorf("fake host: no exec %d", n)
	}
	e.signals = append(e.signals, sig)
	if e.state == domain.ExecRunning && !e.stubborn {
		e.state, e.code = domain.ExecEnded, 128+int(sig)
	}
	return nil
}

func (h *fakeHost) signalsOf(box domain.BoxName, n int) []syscall.Signal {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]syscall.Signal(nil), h.execOf(box, n).signals...)
}

// endExec ends exec n of the Box with code, having printed out.
func (h *fakeHost) endExec(box domain.BoxName, n int, code int, out []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.execOf(box, n)
	e.out, e.state, e.code = out, domain.ExecEnded, code
}

// stopExecForMemory ends exec n of the Box as the kernel does when its memory guard kills it.
func (h *fakeHost) stopExecForMemory(box domain.BoxName, n int, memory int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.execOf(box, n)
	e.state, e.code, e.memory = domain.ExecEnded, 137, memory
}

// loseExec ends exec n of the Box as a Box restart does: its processes go and no exit code is written.
func (h *fakeHost) loseExec(box domain.BoxName, n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.execOf(box, n).state = domain.ExecGone
}

// LookExecs is how every exec of the Box stands, in one look, as the share's files show them.
func (h *fakeHost) LookExecs(_ context.Context, task string, box domain.BoxName, only ...int) (map[int]runner.ExecLook, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.boxLooks++
	for _, p := range h.tasks[task].Parts {
		if p.Name == box.Part() && p.State == "paused" {
			return nil, errors.New("fake host: the container is paused")
		}
	}
	h.lookedFor = append(h.lookedFor, slices.Sorted(slices.Values(only)))
	out := map[int]runner.ExecLook{}
	for i, e := range h.execs[box] {
		out[i+1] = runner.ExecLook{State: e.state, Code: e.code, Bytes: int64(len(e.out))}
	}
	return out, nil
}

// askedAfter is the numbers each look at a Box named since forgetAsked, in order.
func (h *fakeHost) askedAfter() [][]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.lookedFor)
}

func (h *fakeHost) forgetAsked() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lookedFor = nil
}

// looks counts the looks at one exec and at a whole Box the host was asked for.
func (h *fakeHost) looks() (execs, boxes int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.execLooks, h.boxLooks
}

// stubbornExec makes exec n of the Box one no signal stops.
func (h *fakeHost) stubbornExec(box domain.BoxName, n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.execOf(box, n).stubborn = true
}

func (h *fakeHost) commandOf(box domain.BoxName, n int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.execOf(box, n).command
}
