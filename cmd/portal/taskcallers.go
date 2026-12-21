package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// taskCallers reads the tasks that start tasks from the store and notes on them through the task service, as the
// service keeps every row of a task.
type taskCallers struct {
	*store.Store
	tasks *task.Service
}

func (c taskCallers) Note(ctx context.Context, id domain.TaskID, text string) error {
	if _, err := c.tasks.RecordNote(ctx, id, text); err != nil {
		return fmt.Errorf("note on task %s: %w", id, err)
	}
	return nil
}
