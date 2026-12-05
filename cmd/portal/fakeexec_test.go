package main

import (
	"context"
	"errors"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

var errNoExecs = errors.New("fake host: runs no execs")

func (h *fakeHost) StartExec(context.Context, string, domain.BoxName, string) (int, error) {
	return 0, errNoExecs
}

func (h *fakeHost) LookExec(context.Context, string, domain.BoxName, int) (runner.ExecLook, error) {
	return runner.ExecLook{}, errNoExecs
}

func (h *fakeHost) SignalExec(context.Context, string, domain.BoxName, int, syscall.Signal) error {
	return errNoExecs
}

func (h *fakeHost) ReadExec(context.Context, string, domain.BoxName, int, int64, int64) (string, error) {
	return "", errNoExecs
}
