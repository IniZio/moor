package inbound

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// askAdmit asks Admit once, outside the transaction, whether the repository of the delivery can run a task, and takes
// Admit out of cfg so the tasks started inside the transaction hold its connection for no read of GitHub. A delivery
// that no task can start on says why in its outcome, where a person reads why a delivery started nothing.
func askAdmit(ctx context.Context, in domain.Inbound, cfg *task.Config) (*domain.StartRefusedError, error) {
	admit := cfg.Admit
	cfg.Admit = nil
	if admit == nil || in.Occurrence == nil {
		return nil, nil
	}
	err := admit(ctx, in.Occurrence.Incoming.Repo)
	var refused *domain.StartRefusedError
	switch {
	case errors.As(err, &refused):
		return refused, nil
	case err != nil:
		return nil, fmt.Errorf("admit tasks on %s: %w", in.Occurrence.Incoming.Repo, err)
	}
	return nil, nil
}

// outcomeOf is what a delivery's outcome says of the tasks it started: how many of the specs that heard it, and why
// each of the others was passed over.
func outcomeOf(started, heard int, passed []string) string {
	out := fmt.Sprintf("started %d of %d tasks", started, heard)
	if len(passed) > 0 {
		out += ", passed over: " + strings.Join(passed, "; ")
	}
	return out
}

// refusedAll is the result of a delivery whose repository cannot run a task: no spec that heard it starts one.
func refusedAll(specs []domain.SpecFile, refused *domain.StartRefusedError) domain.InboundResult {
	passed := make([]string, len(specs))
	for i, f := range specs {
		passed[i] = fmt.Sprintf("%s: %s", f.Spec.Name, refused.Reason)
	}
	return domain.InboundResult{Outcome: outcomeOf(0, len(specs), passed)}
}
