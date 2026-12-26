package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const (
	noOpener = "ignored: no task opened this pull request"
	// noIssueTask is what a mention on a plain issue is stored with. It looks for no task, since a task is found by the
	// pull request it opened, and an issue is none.
	noIssueTask = "ignored: a comment on an issue starts no task yet"
)

func routes(in domain.Inbound) bool {
	return in.Comment != nil && in.Comment.Addressed() && in.Comment.Unheard() == ""
}

type heardLine struct {
	task domain.TaskID
	line domain.MessageData
}

// receiveMention passes a mention to its task in the transaction that stores the delivery, so a redelivery or another
// replica passes nothing, then hands the line to the session; the holder's tick types it when this replica cannot.
func (s *Service) receiveMention(ctx context.Context, in domain.Inbound) (domain.InboundResult, error) {
	var res domain.InboundResult
	var effects []task.Effect
	var heard *heardLine
	err := s.d.Store.InTx(ctx, func(tx Tx) error {
		var err error
		res, effects, heard, err = s.mention(ctx, tx, in)
		return err
	})
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("receive delivery %s: %w", in.DeliveryID, err)
	}
	after := context.WithoutCancel(ctx)
	s.d.Stop(after, effects)
	if heard != nil && s.d.Hands != nil {
		s.d.Hands.HandHeld(after, heard.task, heard.line)
	}
	return res, nil
}

func (s *Service) mention(ctx context.Context, tx Tx, in domain.Inbound) (domain.InboundResult, []task.Effect, *heardLine, error) {
	first, err := s.claim(ctx, tx, in)
	if err != nil {
		return domain.InboundResult{}, nil, nil, err
	}
	if !first {
		res, err := s.seen(ctx, tx, in)
		return res, nil, nil, err
	}
	res, effects, heard, err := s.route(ctx, tx, in)
	if err != nil {
		return res, nil, nil, err
	}
	if err := tx.FinishInbound(ctx, in.Source, in.DeliveryID, res.Outcome); err != nil {
		return res, nil, nil, fmt.Errorf("finish the delivery: %w", err)
	}
	return res, effects, heard, nil
}

// claim stores the delivery, or takes back one an older replica stored as noted, and says whether to pass it on.
func (s *Service) claim(ctx context.Context, tx Tx, in domain.Inbound) (bool, error) {
	first, err := tx.RecordInbound(ctx, s.stored(in))
	if err != nil {
		return false, fmt.Errorf("store the delivery: %w", err)
	}
	if first {
		return true, nil
	}
	again, err := tx.ReclaimInbound(ctx, in.Source, in.DeliveryID, domain.UnroutedMention)
	if err != nil {
		return false, fmt.Errorf("reclaim the delivery: %w", err)
	}
	return again, nil
}

func (s *Service) route(ctx context.Context, tx Tx, in domain.Inbound) (domain.InboundResult, []task.Effect, *heardLine, error) {
	c := in.Comment
	if c.OnIssue {
		return domain.InboundResult{Outcome: noIssueTask}, nil, nil, nil
	}
	id, found, err := tx.PullOpener(ctx, c.Repo, c.Number)
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("find the task that opened the pull request: %w", err)
	}
	if !found {
		return domain.InboundResult{Outcome: noOpener}, nil, nil, nil
	}
	t, err := tx.Load(ctx, id)
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("load task %s: %w", id, err)
	}
	line := c.Heard(in.Source)
	out, err := task.New(tx, s.d.Clock, s.d.Config).Hear(ctx, id, line)
	if why := notPassed(t, err); why != "" {
		return domain.InboundResult{Outcome: why}, nil, nil, nil
	}
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("pass the mention to task %s: %w", id, err)
	}
	res := domain.InboundResult{Tasks: []domain.TaskID{id}, Outcome: "passed to task " + string(id)}
	if t.Ended() && out.Task.State == domain.Queued {
		res.Outcome += ", which starts again"
	}
	return res, out.Effects, &heardLine{task: id, line: line}, nil
}

// notPassed is the stored outcome when err refused the mention, empty for any other err.
func notPassed(t domain.Task, err error) string {
	var gone *domain.KeyGoneError
	switch {
	case errors.As(err, &gone):
		return "not passed: moor could not continue task " + string(t.ID) + ": " + gone.Error()
	case !errors.Is(err, domain.ErrRefused):
		return ""
	case t.State == domain.Cancelled || t.State == domain.Superseded:
		return "not passed: task " + string(t.ID) + " was stopped and takes no messages"
	}
	return "not passed: task " + string(t.ID) + " takes no messages while it is " + t.State.String()
}
