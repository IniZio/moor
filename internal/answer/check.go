package answer

import (
	"context"
	"encoding/json"
	"errors"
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
	CreateCheck(ctx context.Context, t domain.CheckTarget, c domain.Check) (id string, err error)
	UpdateCheck(ctx context.Context, t domain.CheckTarget, id string, c domain.Check) error
}

// Effects reconciles the check of each task an event started or superseded. The task service runs no hook for them,
// since it moves them inside the event's transaction.
func (s *Service) Effects(ctx context.Context, effects []task.Effect) {
	for _, fx := range effects {
		if fx.Kind == task.Started || fx.Kind == task.Superseded {
			s.Reconcile(ctx, fx.Task)
		}
	}
}

// Moved reconciles the check of a task whose move ends it, or into or out of a failed delivery, and puts a failure in the
// comment. It also takes the Screen link out of the comment of a task that is no longer live. A move to delivering
// leaves the check alone: the publish that made its version reconciled it.
func (s *Service) Moved(ctx context.Context, t domain.Task, from domain.State) error {
	ends := checkEnds(t.State) && !checkEnds(from) && t.State != domain.Delivering
	if ends || t.State == domain.Failed || from == domain.Failed {
		s.Reconcile(ctx, t.ID)
	}
	var unwatched error
	if !t.State.Live() {
		unwatched = s.unwatch(ctx, t)
	}
	return errors.Join(unwatched, s.Failed(ctx, t, from))
}

func checkEnds(st domain.State) bool {
	return st != domain.Queued && st != domain.Starting && st != domain.Running && st != domain.Waiting
}

// Reconcile makes the task's check match the task. A check is a side show, so a failure is only noted on the task.
func (s *Service) Reconcile(ctx context.Context, id domain.TaskID) {
	t, err := s.d.Reads.Load(ctx, id)
	if err != nil {
		slog.Warn("load the task of a check", "task", id, "error", err)
		return
	}
	ck, target, ok := s.checkTarget(t)
	if !ok {
		return
	}
	if err := s.reconcile(ctx, ck, target, t); err != nil {
		if _, recErr := s.d.Tasks.CheckFailed(ctx, t.ID, err.Error()); recErr != nil {
			slog.Warn("record a failed check", "task", t.ID, "error", recErr)
		}
	}
}

// reconcile never puts a found check back in progress, so a late start cannot undo an end. It reads the task again
// after making a check in progress, since an end on another replica may have looked for it before it existed.
func (s *Service) reconcile(ctx context.Context, ck Checker, target domain.CheckTarget, t domain.Task) error {
	want, err := s.shown(ctx, t, target)
	if err != nil {
		return err
	}
	w, err := ck.CheckWriter(ctx)
	if err != nil {
		return fmt.Errorf("write the check: %w", err)
	}
	id, found, err := w.FindCheck(ctx, target, want)
	switch {
	case err != nil:
		return fmt.Errorf("look for the check: %w", err)
	case found && want.Finished:
		return wrapIf("change the check", w.UpdateCheck(ctx, target, id, want))
	case found:
		return nil
	}
	if id, err = w.CreateCheck(ctx, target, want); err != nil || want.Finished {
		return wrapIf("make the check", err)
	}
	if t, err = s.d.Reads.Load(ctx, t.ID); err != nil {
		return fmt.Errorf("load the task again: %w", err)
	}
	if want, err = s.shown(ctx, t, target); err != nil || !want.Finished {
		return err
	}
	return wrapIf("change the check", w.UpdateCheck(ctx, target, id, want))
}

// checkTarget is where the task's check goes. A task has one exactly when its result goes in the comment.
func (s *Service) checkTarget(t domain.Task) (Checker, domain.CheckTarget, bool) {
	if _, _, ok := s.target(t); !ok {
		return nil, domain.CheckTarget{}, false
	}
	ck, ok := s.d.Checkers[t.Event.Source]
	if !ok {
		return nil, domain.CheckTarget{}, false
	}
	target, ok := ck.CheckTarget(*t.Event)
	return ck, target, ok
}

// shown is the check the task shows now: once it has a version, the outcomes of its cases rolled up, or its main
// version's verdict when it has no case, else what its state says. A task that declares outputs reads its cases from the
// check column of the output check.from names, and takes the verdict until that output has a version.
func (s *Service) shown(ctx context.Context, t domain.Task, target domain.CheckTarget) (domain.Check, error) {
	c := domain.Check{Name: domain.CheckName(t.Spec.Name), ExternalID: string(t.ID), RunURL: s.runURL(t.ID)}
	versions, err := s.d.Reads.Versions(ctx, t.ID)
	if err != nil {
		return c, fmt.Errorf("load versions: %w", err)
	}
	all := versions
	versions = domain.MainVersions(versions)
	if !checkEnds(t.State) && len(versions) == 0 {
		return c, nil
	}
	c.Finished, c.Conclusion = true, domain.CheckNeutral
	unposted, err := task.Unposted(ctx, s.d.Reads, t)
	if err != nil {
		return c, fmt.Errorf("read how it failed: %w", err)
	}
	switch {
	case unposted:
		c.ResultURL, c.Title = versions[len(versions)-1].EntryURL, failureText(t.Failure)
	case t.State == domain.Superseded:
		c.Conclusion, c.Title = domain.CheckSkipped, s.replacedBy(ctx, t, target)
	case len(versions) > 0:
		v := versions[len(versions)-1]
		c.ResultURL = v.EntryURL
		c.Conclusion, c.Title = domain.VerdictCheck(v.Line)
		rows, ok, err := s.caseRows(ctx, t, v, all)
		if err != nil {
			return c, err
		}
		if by, found := domain.CasesCheck(rows); ok && found {
			c.Conclusion = by
		}
	case t.State == domain.Cancelled:
		c.Title = "Stopped by a person"
	case t.State == domain.Done:
		c.Title = "Ended with no result"
	default:
		c.Title = failureText(s.reason(ctx, t))
	}
	return c, nil
}

// caseRows are the rows the check of task t is rolled up from. ok is false when there are none to read: a task that
// declares outputs has none until the output check.from names has a version. A task that declares nothing reads the case
// table of its main version v.
func (s *Service) caseRows(ctx context.Context, t domain.Task, v domain.ResultVersion, all []domain.ResultVersion) (rows []domain.CaseRow, ok bool, err error) {
	spec, err := s.specOf(ctx, t)
	if err != nil {
		return nil, false, fmt.Errorf("read the spec of the task: %w", err)
	}
	if spec.Outputs.None() {
		return domain.CaseRows(v.Summary, spec.Words()), true, nil
	}
	rows, ok = spec.Outputs.CheckCases(all)
	return rows, ok, nil
}

func (s *Service) replacedBy(ctx context.Context, t domain.Task, target domain.CheckTarget) string {
	row, found, err := s.d.Reads.NewestState(ctx, t.ID)
	var d domain.StateData
	if err != nil || !found || json.Unmarshal(row.Data, &d) != nil {
		return "Replaced by a newer task"
	}
	by, ok := task.SupersededBy(d.Reason)
	if !ok || strings.HasPrefix(string(by), string(target.Rev)) {
		return "Replaced by a newer task"
	}
	return "Superseded by " + by.Short()
}

func (s *Service) runURL(id domain.TaskID) string {
	if s.d.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(s.d.PublicURL, "/") + "/tasks/" + url.PathEscape(string(id))
}

func wrapIf(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
