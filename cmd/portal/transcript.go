package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// recordTranscript writes the rows a runner read from a harness's log to their task.
func recordTranscript(tasks *task.Service) func(ctx context.Context, id domain.TaskID, rows []domain.TranscriptRow) error {
	return func(ctx context.Context, id domain.TaskID, rows []domain.TranscriptRow) error {
		if _, err := tasks.RecordTranscript(ctx, id, rows); err != nil {
			return fmt.Errorf("record the log of %s: %w", id, err)
		}
		return nil
	}
}
