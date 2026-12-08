package answer

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type Checker interface {
	CheckTarget(ev domain.Event) (domain.CheckTarget, bool)
	CheckWriter(ctx context.Context) (CheckWriter, error)
}

// CheckWriter makes and changes checks. Find looks a check up again by its name and external id, so any process that
// holds nothing of the check can still change it.
type CheckWriter interface {
	FindCheck(ctx context.Context, t domain.CheckTarget, c domain.Check) (id string, found bool, err error)
	CreateCheck(ctx context.Context, t domain.CheckTarget, c domain.Check) error
	UpdateCheck(ctx context.Context, t domain.CheckTarget, id string, c domain.Check) error
}

// Effects acts on the effects of an event that the task service reports: a new task gets its check, and a task a
// newer rev ended gets its check skipped. A check is a side show, so a failure is noted on the task and goes no
// further.
func (s *Service) Effects(ctx context.Context, effects []task.Effect) {
	for _, fx := range effects {
		if fx.Kind == task.Started {
			s.check(ctx, fx.Task, true, nil)
		}
		if fx.Kind == task.Superseded {
			s.check(ctx, fx.Task, false, func(c *domain.Check) {
				c.Finished, c.Conclusion, c.Title = true, domain.CheckSkipped, "Superseded by "+fx.Rev.Short()
			})
		}
	}
}

func (s *Service) checkVerdict(ctx context.Context, fx task.Effect) {
	versions, err := s.d.Reads.Versions(ctx, fx.Task)
	if err != nil || fx.Version < 1 || fx.Version > len(versions) {
		return
	}
	v := versions[fx.Version-1]
	s.check(ctx, fx.Task, false, func(c *domain.Check) {
		c.Finished, c.ResultURL = true, v.EntryURL
		c.Conclusion, c.Title = domain.VerdictCheck(v.Line)
	})
}

func (s *Service) checkEnded(ctx context.Context, t domain.Task, reason string) {
	s.check(ctx, t.ID, false, func(c *domain.Check) {
		c.Finished, c.Conclusion, c.Title = true, domain.CheckNeutral, failureText(reason)
	})
}

// check makes or changes the task's check. The check starts from what a task shows from its start, and end, when
// not nil, sets what the moment adds. With onlyNew it makes the check when none exists and leaves one that does, so a
// start that arrives late cannot undo an end.
func (s *Service) check(ctx context.Context, id domain.TaskID, onlyNew bool, end func(*domain.Check)) {
	t, err := s.d.Reads.Load(ctx, id)
	if err != nil || !t.EventStarted() {
		return
	}
	ck, ok := s.d.Checkers[t.Event.Source]
	if !ok {
		return
	}
	target, ok := ck.CheckTarget(*t.Event)
	if !ok {
		return
	}
	c := domain.Check{Name: domain.CheckName(t.Spec.Name), ExternalID: string(t.ID), RunURL: s.runURL(t.ID)}
	if end != nil {
		end(&c)
	}
	if err := s.putCheck(ctx, ck, target, c, onlyNew); err != nil {
		if _, recErr := s.d.Tasks.CheckFailed(ctx, t.ID, err.Error()); recErr != nil {
			slog.Warn("record a failed check", "task", t.ID, "error", recErr)
		}
	}
}

func (s *Service) putCheck(ctx context.Context, ck Checker, target domain.CheckTarget, c domain.Check, onlyNew bool) error {
	w, err := ck.CheckWriter(ctx)
	if err != nil {
		return fmt.Errorf("write the check: %w", err)
	}
	id, found, err := w.FindCheck(ctx, target, c)
	switch {
	case err != nil:
		return fmt.Errorf("look for the check: %w", err)
	case found && onlyNew:
		return nil
	case found:
		if err := w.UpdateCheck(ctx, target, id, c); err != nil {
			return fmt.Errorf("change the check: %w", err)
		}
		return nil
	}
	if err := w.CreateCheck(ctx, target, c); err != nil {
		return fmt.Errorf("make the check: %w", err)
	}
	return nil
}

func (s *Service) runURL(id domain.TaskID) string {
	if s.d.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(s.d.PublicURL, "/") + "/tasks/" + url.PathEscape(string(id))
}
