package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/transcript"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

// Transcript follows the harness's transcript files in the desk, nil for a harness whose transcript no parser reads.
func (h host) Transcript(task, harness string) runner.TranscriptTail {
	f, ok := transcript.Follow(harness)
	if !ok {
		return nil
	}
	return &deskTail{h: h, task: domain.TaskID(task), f: f}
}

type deskTail struct {
	h    host
	task domain.TaskID
	f    *transcript.Follower
}

func (t *deskTail) Next(ctx context.Context) ([]domain.TranscriptRow, error) {
	rwc, err := t.h.d.Exec(ctx, t.task, docker.Desk, append([]string{"sh"}, t.f.Args()...)...)
	if err != nil {
		return nil, fmt.Errorf("read the log of %s: %w", t.task, err)
	}
	defer func() { _ = rwc.Close() }()
	items, err := t.f.Read(rwc)
	if err != nil {
		err = fmt.Errorf("the log of %s: %w", t.task, err)
	}
	return transcript.Rows(items), err
}
