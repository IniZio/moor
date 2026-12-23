package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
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

// tryDraft is the draft of the Try that started t, an error that is domain.ErrNotFound when no Try did or its Try holds no
// draft.
func tryDraft(ctx context.Context, db *store.Store, t domain.Task) (domain.SpecVersions, error) {
	change, err := db.TryChangeOf(ctx, t.ID)
	if err != nil {
		return domain.SpecVersions{}, fmt.Errorf("the draft of task %s: %w", t.ID, err)
	}
	c, ok := change.(domain.SpecVersions)
	if !ok || c.Text == "" {
		return domain.SpecVersions{}, fmt.Errorf("the draft of task %s: %w: its Try holds no draft", t.ID, domain.ErrNotFound)
	}
	return c, nil
}

// runText reads the saved task text a task runs: the draft its Try holds for a task that runs one, else the version of
// its saved task it started under.
func runText(db *store.Store) func(context.Context, domain.Task) (domain.TaskSpec, error) {
	return func(ctx context.Context, t domain.Task) (domain.TaskSpec, error) {
		if t.DraftOf == "" {
			return taskSpecOf(db)(ctx, t)
		}
		c, err := tryDraft(ctx, db, t)
		if err != nil {
			return domain.TaskSpec{}, err
		}
		draft, err := yamlfile.ParseOwnSpec([]byte(c.Text))
		if err != nil {
			return domain.TaskSpec{}, fmt.Errorf("the draft of task %s: %w", t.ID, err)
		}
		return domain.TaskSpec(draft), nil
	}
}
