package inbound

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// The beginnings of the outcomes of a mention on a thread no task held, which the card it asks for is read from.
const (
	outcomeStarted    = "started task "
	outcomeWaiting    = "waiting: "
	outcomeNotStarted = "not started: "
)

// cardOf is the card a mention's stored outcome asked for, CardNone for a mention that reached a task or was ignored.
func cardOf(outcome string) domain.StartCard {
	switch {
	case strings.HasPrefix(outcome, outcomeStarted):
		return domain.CardStarted
	case strings.HasPrefix(outcome, outcomeWaiting):
		return domain.CardConnect
	case strings.HasPrefix(outcome, outcomeNotStarted):
		return domain.CardNotStarted
	}
	return domain.CardNone
}

// startMention starts the task of thread k, which no task holds, for the person the comment's author is linked to, on
// their own key, in the transaction that stored the delivery: a redelivery, or the same delivery on another replica,
// finds the delivery stored and starts nothing. The first mention of a thread opens its row before it starts, as a said
// line does, so a second mention at the same instant waits for that row and reaches its task. An author not linked yet
// opens no row: the thread stays free for the next writer, and the mention waits on its comment for Connect. A start
// moor refuses leaves the row with no task, and the next linked writer's mention starts it on their own key. st is what
// the start reads, made before the transaction; errUnread asks for it.
func (s *Service) startMention(ctx context.Context, tx Tx, in domain.Inbound, k domain.ThreadKey, found bool, st *starting) (mentioned, error) {
	if !st.whole() {
		return mentioned{}, errUnread
	}
	if st.err != nil {
		return mentioned{}, st.err
	}
	c := in.Comment
	switch why := c.MayStart(st.by, st.linked, st.by); {
	case why == domain.StartNotConnected:
		wait := outcomeWaiting + c.Author + "'s " + c.Surface + " account is not connected to moor " + c.WaitMark()
		return mentioned{res: domain.InboundResult{Outcome: wait, Card: domain.CardConnect, Reason: why}}, nil
	case why != domain.StartMay:
		return mentioned{res: domain.InboundResult{Outcome: c.Unheard(), Reason: why}}, nil
	}
	if !found {
		line := c.Heard(in.Source)
		opened, err := tx.OpenThread(ctx, k, domain.Thread{StartedBy: st.by, Line: &line}, s.d.Clock.Now())
		if err != nil {
			return mentioned{}, fmt.Errorf("open the thread: %w", err)
		}
		if !opened {
			return s.route(ctx, tx, in, st)
		}
	}
	return s.startOnThread(ctx, tx, in, k, *st.plan)
}

// startOnThread starts the task of thread k as p planned it and gives the thread that task. Of two starts at once on a
// thread whose start was refused before, the second finds the thread taken and its transaction routes again.
func (s *Service) startOnThread(ctx context.Context, tx Tx, in domain.Inbound, k domain.ThreadKey, p plan) (mentioned, error) {
	out, err := s.mentionStart(ctx, tx, in, p)
	if why := startRefusal(err); why != "" {
		if err := tx.ClearThreadText(ctx, k); err != nil {
			return mentioned{}, fmt.Errorf("clear the thread's text: %w", err)
		}
		why = outcomeNotStarted + why + " " + in.Comment.WaitMark()
		return mentioned{res: domain.InboundResult{Outcome: why, Card: domain.CardNotStarted}}, nil
	}
	if err != nil {
		return mentioned{}, err
	}
	id := out.Task.ID
	took, err := tx.StartThread(ctx, k, id)
	if err != nil {
		return mentioned{}, fmt.Errorf("start the thread: %w", err)
	}
	if !took {
		return mentioned{}, errRaced
	}
	if err := tx.LinkInbound(ctx, in.Source, in.DeliveryID, id); err != nil {
		return mentioned{}, fmt.Errorf("link the delivery to task %s: %w", id, err)
	}
	res := domain.InboundResult{Tasks: []domain.TaskID{id}, Outcome: outcomeStarted + string(id), Card: domain.CardStarted}
	return mentioned{res: res, effects: out.Effects}, nil
}

// startRefusal is the sentence that says why a start was refused as it was made, empty for any other err.
func startRefusal(err error) string {
	var (
		missing    *domain.MissingKeyError
		refused    *domain.StartRefusedError
		settings   *task.RepoSettingsError
		cannot     *domain.CannotActError
		notAllowed *domain.NotAllowedError
	)
	switch {
	case errors.As(err, &missing):
		return missing.Need()
	case errors.As(err, &refused), errors.As(err, &settings), errors.As(err, &cannot), errors.As(err, &notAllowed),
		errors.Is(err, domain.ErrBadLink), errors.Is(err, domain.ErrBadRunInput):
		return err.Error()
	}
	return ""
}

// mentionStart makes the task p planned in the transaction: the saved task the comment began with the name of, else a
// prompt task. A start p could not read fails as it would have here.
func (s *Service) mentionStart(ctx context.Context, tx Tx, in domain.Inbound, p plan) (task.Outcome, error) {
	if p.err != nil {
		return task.Outcome{}, p.err
	}
	svc := task.New(tx, s.d.Clock, p.tasks)
	if p.saved == nil {
		return svc.StartByPerson(ctx, p.prompt) //nolint:wrapcheck // the task service's own words
	}
	return mentionSaved(ctx, svc, in, *p.saved, p.rest)
}

// mentionSaved starts the saved task's event ev on the comment's thread, with rest as its first message. With no rest
// the comment is still its first row, for the reply, held for nothing.
func mentionSaved(ctx context.Context, svc *task.Service, in domain.Inbound, ev task.EventInput, rest string) (task.Outcome, error) {
	c := in.Comment
	out, err := svc.StartByEvent(ctx, ev)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("start %s: %w", ev.Spec.Name, err)
	}
	said := c.Heard(in.Source)
	said.Text = rest
	if rest == "" {
		said.Text = c.Ask
	} else {
		said.Held = domain.HeldStart
	}
	first, err := svc.RecordMessage(ctx, ev.ID, said)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("record the first message of task %s: %w", ev.ID, err)
	}
	out.Effects = append(append(out.Effects, first.Effects...), task.Effect{Kind: task.Started, Task: ev.ID})
	return out, nil
}
