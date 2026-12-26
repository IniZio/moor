package web

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// specOfRun is the spec version task t ran under, the zero spec when the portal reads none.
func (s *server) specOfRun(ctx context.Context, t domain.Task) (domain.TaskSpec, error) {
	if s.deps.TaskSpec == nil {
		return domain.TaskSpec{}, nil
	}
	spec, err := s.deps.TaskSpec(ctx, t)
	if err != nil {
		return domain.TaskSpec{}, fmt.Errorf("the saved task of task %s: %w", t.ID, err)
	}
	return spec, nil
}
