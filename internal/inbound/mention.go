package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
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
	res, err := s.racedTx(ctx, in, nil, func(tx Tx, st *starting) (mentioned, error) { return s.mention(ctx, tx, in, st) })
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("receive delivery %s: %w", in.DeliveryID, err)
	}
	return res, nil
}

// mentioned is what a mention's transaction did: the result, the effects of its task, and the line to hand its session.
type mentioned struct {
	res     domain.InboundResult
	effects []task.Effect
	heard   *heardLine
	// lines are the tasks whose thread line the mention changed.
	lines []domain.Task
}

// errUnread is a route that must start its thread's task and was not given what the start reads: the transaction ends,
// the start is read with none open, and the route runs again.
var errUnread = errors.New("the start was not read")

// racedTx runs fn in a transaction with st, what a start on the comment's thread reads, nil when nothing was read yet.
// It runs fn again when another transaction's start took the thread first, which fn then reads, and when fn must start
// the thread's task and st lacks the start: the transaction holds a connection and the start's reads take one of their
// own, so they are made between the two, with none open. It carries out what the committed one left.
func (s *Service) racedTx(ctx context.Context, in domain.Inbound, st *starting, fn func(tx Tx, st *starting) (mentioned, error)) (domain.InboundResult, error) {
	var out mentioned
	err := errRaced
	st = s.mentionAhead(ctx, in, st)
	for i := 0; i <= raceTries && (errors.Is(err, errRaced) || errors.Is(err, errUnread)); i++ {
		if errors.Is(err, errUnread) {
			st = s.readStart(ctx, in, st)
		}
		err = s.d.Store.InTx(ctx, func(tx Tx) error {
			var err error
			out, err = fn(tx, st)
			return err
		})
	}
	if err != nil {
		return domain.InboundResult{}, err //nolint:wrapcheck // the caller names the delivery
	}
	s.afterMention(ctx, out)
	return out.res, nil
}

// afterMention carries out what a committed mention left: the effects of its task, the line to hand its session, and
// the thread lines it changed.
func (s *Service) afterMention(ctx context.Context, out mentioned) {
	after := context.WithoutCancel(ctx)
	s.d.Stop(after, out.effects)
	if out.heard != nil && s.d.Hands != nil {
		s.d.Hands.HandHeld(after, out.heard.task, out.heard.line)
	}
	s.showLines(after, out.lines)
}

func (s *Service) mention(ctx context.Context, tx Tx, in domain.Inbound, st *starting) (mentioned, error) {
	first, err := s.claim(ctx, tx, in)
	if err != nil {
		return mentioned{}, err
	}
	if !first {
		return s.seenMention(ctx, tx, in)
	}
	return s.routeAndFinish(ctx, tx, in, st)
}

// seenMention is the answer to a mention stored before: what came of it, with the card it asked for, so a card a crash
// lost is posted on the redelivery. The card is found by its key before it is posted, so it is never posted twice.
func (s *Service) seenMention(ctx context.Context, tx Tx, in domain.Inbound) (mentioned, error) {
	res, err := s.seen(ctx, tx, in)
	res.Card = cardOf(res.Outcome)
	return mentioned{res: res}, err
}

// routeAndFinish routes a mention this transaction took and stores what came of it.
func (s *Service) routeAndFinish(ctx context.Context, tx Tx, in domain.Inbound, st *starting) (mentioned, error) {
	out, err := s.route(ctx, tx, in, st)
	if err != nil {
		return mentioned{}, err
	}
	if err := tx.FinishInbound(ctx, in.Source, in.DeliveryID, out.res.Outcome); err != nil {
		return mentioned{}, fmt.Errorf("finish the delivery: %w", err)
	}
	return out, nil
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

// route passes a mention to the task of its thread: the one its threads row holds, else, for a pull request a task
// opened before threads were kept, that task. A thread with neither starts its task, with what st read of the start.
func (s *Service) route(ctx context.Context, tx Tx, in domain.Inbound, st *starting) (mentioned, error) {
	c := in.Comment
	k := c.ThreadKey(in.Source)
	th, found, err := tx.Thread(ctx, k)
	if err != nil {
		return mentioned{}, fmt.Errorf("read the thread: %w", err)
	}
	if found && th.Task != "" {
		return s.hearOn(ctx, tx, in, th.Task)
	}
	id, opened, err := tx.PullOpener(ctx, c.Repo, c.Number)
	if err != nil {
		return mentioned{}, fmt.Errorf("find the task that opened the pull request: %w", err)
	}
	if opened {
		return s.hearOn(ctx, tx, in, id)
	}
	return s.startMention(ctx, tx, in, k, found, st)
}

// hearOn passes the mention to task id.
func (s *Service) hearOn(ctx context.Context, tx Tx, in domain.Inbound, id domain.TaskID) (mentioned, error) {
	c := in.Comment
	t, err := tx.Load(ctx, id)
	if err != nil {
		return mentioned{}, fmt.Errorf("load task %s: %w", id, err)
	}
	line := c.Heard(in.Source)
	var lines lineChanges
	out, err := s.taskOn(tx, &lines).Hear(ctx, id, line)
	if why := notPassed(t, err); why != "" {
		return mentioned{res: domain.InboundResult{Outcome: why}}, nil
	}
	if err != nil {
		return mentioned{}, fmt.Errorf("pass the mention to task %s: %w", id, err)
	}
	res := domain.InboundResult{Tasks: []domain.TaskID{id}, Outcome: "passed to task " + string(id)}
	if t.Ended() && out.Task.State == domain.Queued {
		res.Outcome += ", which starts again"
	}
	return mentioned{res: res, effects: out.Effects, heard: &heardLine{task: id, line: line}, lines: lines.tasks}, nil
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
