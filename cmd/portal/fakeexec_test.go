package main

import (
	"context"
	"errors"
	"slices"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// Shell gives an echoing terminal and keeps it in shells, with the Box it is in.
func (h *fakeHost) Shell(_ context.Context, _ string, box domain.BoxName, _ wire.Size) (runner.TTY, error) {
	t := &echoTTY{mode: "shell", box: box, out: make(chan []byte, 16), closed: make(chan struct{})}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.shells = append(h.shells, t)
	return t, nil
}

// shellBoxes are the Boxes of the shells opened, in order.
func (h *fakeHost) shellBoxes() []domain.BoxName {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]domain.BoxName, 0, len(h.shells))
	for _, t := range h.shells {
		out = append(out, t.box)
	}
	return out
}

// shellsEnded is true once a shell was opened and every one opened is closed.
func (h *fakeHost) shellsEnded() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.shells {
		select {
		case <-t.closed:
		default:
			return false
		}
	}
	return len(h.shells) > 0
}

var errNoExecs = errors.New("fake host: runs no execs")

// StartExec starts exec 2, which runs until the test ends with no output.
func (h *fakeHost) StartExec(context.Context, string, domain.BoxName, string, string, string) (int, error) {
	return 2, nil
}

// LookExec finds exec 2 running until execEnded, and tells looked, when set, of each look.
func (h *fakeHost) LookExec(_ context.Context, _ string, _ domain.BoxName, n int) (runner.ExecLook, error) {
	if n != 2 {
		return runner.ExecLook{State: domain.ExecUnknown}, nil
	}
	h.mu.Lock()
	looked, ended := h.execLooked, h.execEnded
	h.mu.Unlock()
	if ended {
		return runner.ExecLook{State: domain.ExecEnded}, nil
	}
	if looked != nil {
		select {
		case looked <- struct{}{}:
		default:
		}
	}
	return runner.ExecLook{State: domain.ExecRunning}, nil
}

// LookExecs finds exec 2 as LookExec does when asked for it, and tells looked nothing, so looked hears only of waits.
// A runner that starts, asking for every exec, finds none and watches no exec of this host.
func (h *fakeHost) LookExecs(_ context.Context, _ string, _ domain.BoxName, only ...int) (map[int]runner.ExecLook, error) {
	if !slices.Contains(only, 2) {
		return nil, nil
	}
	h.mu.Lock()
	ended := h.execEnded
	h.mu.Unlock()
	if ended {
		return map[int]runner.ExecLook{2: {State: domain.ExecEnded}}, nil
	}
	return map[int]runner.ExecLook{2: {State: domain.ExecRunning}}, nil
}

func (h *fakeHost) SignalExec(context.Context, string, domain.BoxName, int, syscall.Signal) error {
	return errNoExecs
}

func (h *fakeHost) ReadExec(context.Context, string, domain.BoxName, int, int64, int64) (string, error) {
	return "", nil
}
