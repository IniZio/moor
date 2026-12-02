package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Tries keeps a started Try.
type Tries interface {
	AddTry(ctx context.Context, t domain.HomeTry) (domain.TryID, error)
}

// StartTry starts the tasks of the Try's plan. A start that fails ends the batch; the Try keeps the tasks already
// started, and the error says which start failed.
func (s *Service) StartTry(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error) {
	if s.d.Tries == nil {
		return 0, domain.ErrRunUnsupported
	}
	if err := in.Check(); err != nil {
		return 0, fmt.Errorf("try: %w", err)
	}
	t := domain.HomeTry{TryStart: in, By: by}
	var failed error
	for _, p := range in.Plan() {
		file, err := s.specOn(ctx, in.Spec, domain.RunOn{HomeRef: in.Ref(p.Arm)})
		var out task.Outcome
		if err == nil {
			out, err = s.once(ctx, file, runKind{measured: true}, p.Case, by, sight)
		}
		if err != nil {
			failed = fmt.Errorf("start %s of %s: %w", p.Arm, p.Case, err)
			break
		}
		p.Task = out.Task.ID
		t.Tasks = append(t.Tasks, p)
	}
	if len(t.Tasks) == 0 {
		return 0, failed
	}
	id, err := s.d.Tries.AddTry(context.WithoutCancel(ctx), t)
	if err != nil {
		return 0, errors.Join(failed, fmt.Errorf("keep the try: %w", err))
	}
	return id, failed
}
