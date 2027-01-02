package main

import (
	"context"
	"fmt"
	"io"
	"syscall"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (h host) StartExec(ctx context.Context, task string, box domain.BoxName, dir, command, token string) (int, error) {
	n, err := h.d.StartExec(ctx, domain.TaskID(task), boxOf(box), dir, command, token)
	if err != nil {
		return 0, fmt.Errorf("in the Box: %w", err)
	}
	return n, nil
}

// shellLine starts the session shell ssh starts, so a person's shell gets the session env, proxy included, from the one
// file box-entry.sh writes. A Box from an image older than that file gets bash, or sh without it, as a login shell in
// the work tree, in the Box's group work, as a person's commands are the Box's commands.
const shellLine = `[ -f "$HOME/.ssh/session-env" ] && exec "$HOME/.ssh/ns-shell"
` + docker.IntoWork + "; cd " + domain.Workspace + " 2>/dev/null; command -v bash >/dev/null && exec bash -l; exec sh -l"

func (h host) Shell(ctx context.Context, task string, box domain.BoxName, s wire.Size) (runner.TTY, error) {
	t, err := h.d.ExecTTY(ctx, domain.TaskID(task), docker.Part(boxOf(box).Part()), s.Cols, s.Rows, "sh", "-c", shellLine)
	if err != nil {
		return nil, fmt.Errorf("shell in the Box: %w", err)
	}
	return tty{t}, nil
}

func (h host) Screen(ctx context.Context, task string, box domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	s, err := h.d.Screen(ctx, domain.TaskID(task), boxOf(box), steer)
	if err != nil {
		return nil, fmt.Errorf("screen of the Box: %w", err)
	}
	return s, nil
}

func (h host) LookExec(ctx context.Context, task string, box domain.BoxName, n int) (runner.ExecLook, error) {
	got, err := h.d.LookExec(ctx, domain.TaskID(task), boxOf(box), n)
	if err != nil {
		return runner.ExecLook{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.ExecLook(got), nil
}

func (h host) LookExecs(ctx context.Context, task string, box domain.BoxName, only ...int) (map[int]runner.ExecLook, error) {
	got, err := h.d.LookExecs(ctx, domain.TaskID(task), boxOf(box), only...)
	if err != nil {
		return nil, fmt.Errorf("in the Box: %w", err)
	}
	out := make(map[int]runner.ExecLook, len(got))
	for n, look := range got {
		out[n] = runner.ExecLook(look)
	}
	return out, nil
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

func (h host) ClearShare(ctx context.Context, task string) error {
	if err := h.d.ClearShare(ctx, domain.TaskID(task)); err != nil {
		return fmt.Errorf("in the Box: %w", err)
	}
	return nil
}

func (h host) DeskFiles(ctx context.Context, task, dir, pattern string) ([]wire.SharedFile, error) {
	files, err := h.d.DeskFiles(ctx, domain.TaskID(task), dir, pattern)
	if err != nil {
		return nil, fmt.Errorf("on the desk: %w", err)
	}
	got := make([]wire.SharedFile, 0, len(files))
	for _, f := range files {
		got = append(got, wire.SharedFile(f))
	}
	return got, nil
}

func (h host) OpenDesk(ctx context.Context, task, dir, path string) (io.ReadCloser, error) {
	r, err := h.d.OpenDesk(ctx, domain.TaskID(task), dir, path)
	if err != nil {
		return nil, fmt.Errorf("on the desk: %w", err)
	}
	return r, nil
}

func (h host) PutDesk(ctx context.Context, task, dir, path string, body []byte) error {
	if err := h.d.PutDesk(ctx, domain.TaskID(task), dir, path, body); err != nil {
		return fmt.Errorf("on the desk: %w", err)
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
