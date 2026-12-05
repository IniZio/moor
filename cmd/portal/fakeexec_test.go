package main

import (
	"context"
	"errors"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

var errNoExecs = errors.New("fake host: runs no execs")

// StartExec starts exec 2, which runs until the test ends with no output.
func (h *fakeHost) StartExec(context.Context, string, domain.BoxName, string, string) (int, error) {
	return 2, nil
}

// LookExec finds exec 2 running, and tells looked, when set, of each look.
func (h *fakeHost) LookExec(_ context.Context, _ string, _ domain.BoxName, n int) (runner.ExecLook, error) {
	if n != 2 {
		return runner.ExecLook{State: domain.ExecUnknown}, nil
	}
	h.mu.Lock()
	looked := h.execLooked
	h.mu.Unlock()
	if looked != nil {
		select {
		case looked <- struct{}{}:
		default:
		}
	}
	return runner.ExecLook{State: domain.ExecRunning}, nil
}

func (h *fakeHost) SignalExec(context.Context, string, domain.BoxName, int, syscall.Signal) error {
	return errNoExecs
}

func (h *fakeHost) ReadExec(context.Context, string, domain.BoxName, int, int64, int64) (string, error) {
	return "", nil
}
