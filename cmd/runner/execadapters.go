package main

import (
	"context"
	"fmt"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

func (h host) StartExec(ctx context.Context, task string, box domain.BoxName, dir, command string) (int, error) {
	n, err := h.d.StartExec(ctx, domain.TaskID(task), boxOf(box), dir, command)
	if err != nil {
		return 0, fmt.Errorf("in the Box: %w", err)
	}
	return n, nil
}

func (h host) LookExec(ctx context.Context, task string, box domain.BoxName, n int) (runner.ExecLook, error) {
	got, err := h.d.LookExec(ctx, domain.TaskID(task), boxOf(box), n)
	if err != nil {
		return runner.ExecLook{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.ExecLook(got), nil
}

func (h host) SignalExec(ctx context.Context, task string, box domain.BoxName, n int, sig syscall.Signal) error {
	if err := h.d.SignalExec(ctx, domain.TaskID(task), boxOf(box), n, sig); err != nil {
		return fmt.Errorf("in the Box: %w", err)
	}
	return nil
}

func (h host) ReadExec(ctx context.Context, task string, box domain.BoxName, n int, off, size int64) (string, error) {
	got, err := h.d.ReadExec(ctx, domain.TaskID(task), boxOf(box), n, off, size)
	if err != nil {
		return "", fmt.Errorf("in the Box: %w", err)
	}
	return got, nil
}
