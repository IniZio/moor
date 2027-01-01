package web

import (
	"context"
	"fmt"
)

// taskStampOf is the state of the task table the person's sight sees, read before the rows a page draws from it so a
// change between the two is told. It is empty where there are no tasks to follow.
func (s *server) taskStampOf(ctx context.Context) (string, error) {
	if s.deps.Tasks == nil {
		return "", nil
	}
	stamp, err := s.deps.Tasks.TaskStamp(ctx, sightOf(ctx))
	if err != nil {
		return "", fmt.Errorf("task stamp: %w", err)
	}
	return stamp, nil
}
