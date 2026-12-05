package main

import (
	"context"
	"fmt"
	"io"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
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

func (h host) ShareFiles(ctx context.Context, task, path string) (wire.ResultScanned, error) {
	dir, files, err := h.d.ShareFiles(ctx, domain.TaskID(task), path)
	if err != nil {
		return wire.ResultScanned{}, fmt.Errorf("on the desk: %w", err)
	}
	got := wire.ResultScanned{Dir: dir, Files: make([]wire.SharedFile, 0, len(files))}
	for _, f := range files {
		got.Files = append(got.Files, wire.SharedFile(f))
	}
	return got, nil
}

func (h host) OpenShare(ctx context.Context, task, path string) (io.ReadCloser, error) {
	r, err := h.d.OpenShare(ctx, domain.TaskID(task), path)
	if err != nil {
		return nil, fmt.Errorf("on the desk: %w", err)
	}
	return r, nil
}

func (h host) ReadExec(ctx context.Context, task string, box domain.BoxName, n int, off, size int64) (string, error) {
	got, err := h.d.ReadExec(ctx, domain.TaskID(task), boxOf(box), n, off, size)
	if err != nil {
		return "", fmt.Errorf("in the Box: %w", err)
	}
	return got, nil
}
