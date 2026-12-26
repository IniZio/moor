package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// preflight refuses a Try before any of its tasks starts, so no case starts and the one after it fails: a case whose
// repository cannot run a task, or one whose default branch head cannot be read.
func (s *Service) preflight(ctx context.Context, in domain.TryStart, arms func(context.Context, domain.TryArm) (tryArm, error), run *tryRun, sight domain.Sight) error {
	if err := s.casesRunnable(ctx, in, arms, run, sight); err != nil {
		return err
	}
	return s.pinHeads(ctx, in, arms, run, sight)
}

// caseAt is a case of a Try and the repository its tasks start on.
type caseAt struct {
	input string
	repo  domain.Repo
}

// casesRunnable refuses a Try when the repository of a case cannot run a task, naming the case when the Try has
// several. A case that cannot be read, or whose repository its starter may not start on, is left to its start to refuse.
func (s *Service) casesRunnable(ctx context.Context, in domain.TryStart, arms func(context.Context, domain.TryArm) (tryArm, error), run *tryRun, sight domain.Sight) error {
	admit := s.d.Config.Admit
	if admit == nil {
		return nil
	}
	for _, c := range s.casesAt(ctx, in, arms, run, sight) {
		if err := refusedAt(admit(ctx, c.repo), c.input, len(in.Cases)); err != nil {
			return err
		}
	}
	return nil
}

// casesAt lists each repository the Try's tasks start on once, with the first case that names it.
func (s *Service) casesAt(ctx context.Context, in domain.TryStart, arms func(context.Context, domain.TryArm) (tryArm, error), run *tryRun, sight domain.Sight) []caseAt {
	var out []caseAt
	seen := map[domain.Repo]bool{}
	for _, input := range in.Cases {
		for _, name := range domain.TryArms {
			if repo, ok := s.caseRepo(ctx, arms, name, input, run, sight); ok && !seen[repo] {
				seen[repo] = true
				out = append(out, caseAt{input, repo})
			}
		}
	}
	return out
}

// caseRepo is the repository the arm's task on the case starts on, false when the case is left to its start to refuse.
func (s *Service) caseRepo(ctx context.Context, arms func(context.Context, domain.TryArm) (tryArm, error), name domain.TryArm, input string, run *tryRun, sight domain.Sight) (domain.Repo, bool) {
	arm, err := arms(ctx, name)
	if err != nil {
		return domain.Repo{}, false
	}
	occ, err := s.armEvent(ctx, arm, input, run)
	repo := occ.Incoming.Repo
	return repo, err == nil && s.allowed(ctx, arm.file.Spec, repo) == nil && sight.StartRefusal(repo) == ""
}

// refusedAt is err, with the case named when the Try has several.
func refusedAt(err error, input string, cases int) error {
	var refused *domain.StartRefusedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused) && cases > 1:
		return &domain.StartRefusedError{Reason: refused.Reason, Case: input}
	}
	return fmt.Errorf("admit: %w", err)
}
