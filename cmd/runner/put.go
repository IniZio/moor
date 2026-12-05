package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/runner"
)

// Put writes text to path in the desk, through the environment, which carries any text but NUL.
func (s sessions) Put(ctx context.Context, task, path, text string) error {
	c, err := s.dial(ctx, task)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	r, err := c.Exec(ctx, herdr.ExecReq{Argv: []string{"sh", "-c", `printf %s "$MOOR_PROMPT" > "$1"`, "sh", path}, Env: map[string]string{"MOOR_PROMPT": text}, Timeout: 30})
	if err == nil && (r.Code == nil || *r.Code != 0) {
		err = fmt.Errorf("%s", strings.TrimSpace(string(r.Stderr)))
	}
	if err != nil {
		return fmt.Errorf("write %s in the desk of %s: %w", path, task, err)
	}
	return nil
}

func (s sessions) Resumed(ctx context.Context, task string) (bool, error) {
	c, err := s.dial(ctx, task)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close() }()
	r, err := c.Exec(ctx, herdr.ExecReq{Argv: []string{"test", "-e", runner.ResumedFile}, Timeout: 30})
	if err != nil {
		return false, fmt.Errorf("read %s in the desk of %s: %w", runner.ResumedFile, task, err)
	}
	return r.Code != nil && *r.Code == 0, nil
}
