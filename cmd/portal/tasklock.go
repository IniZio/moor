package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// taskLocks keeps each task's lock with the home commit its skills are read at, the newest for a task with none, and
// the pins of that commit's lock file. A home commit the home no longer gives refuses the start.
func taskLocks(db *store.Store, home skillSource) func(context.Context, domain.Task, domain.Lock) (*domain.Lock, error) {
	return func(ctx context.Context, t domain.Task, l domain.Lock) (*domain.Lock, error) {
		set, err := home.SkillsAt(ctx, t.HomeCommit)
		var gone *unreachableHome
		if errors.As(err, &gone) {
			return nil, &machine.RefusedStart{Reason: gone.Error()}
		}
		if err != nil {
			return nil, fmt.Errorf("lock of task %s: %w", t.ID, err)
		}
		l.Home, l.Skills = set.Commit, set.Pins
		if l.Home == "" {
			l.Unknown["home"] = "this portal reads no team home from a repository"
		}
		return db.KeepLock(ctx, t.ID, l)
	}
}
