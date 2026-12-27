package inbound

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ClaimWait is how long after it was kept a line that answers waits while another decider claims its question, before it
// goes to its task as a steer. A claim lasts at most 60 s (the portal's decideLease), so a claim held when the line was
// kept is over within 60 s of it, and 15 s more is three passes of a 5 s reader to see the question answered or free.
const ClaimWait = 75 * time.Second

// errClaimWait leaves a line for the next pass, with none of its tries spent: another decider claims its question now.
var errClaimWait = errors.New("another decider claims the question the line answers")

// Answers is the portal's road to answer a task's ask, the one a person's answer in the portal takes. It runs with no
// transaction held and takes connections of its own. The answer keeps line, the said line it comes from, so a later pass
// of that line finds the ask answered by it. It refuses with domain.ErrRefused an answer it stored nothing for: an ask
// answered already, a task that no longer waits, or another decider at work on the ask.
type Answers interface {
	Answer(ctx context.Context, id domain.TaskID, ask int64, words string, by domain.Person, line string) error
}

// Answering gives the service the road a said line answers by, and gives the service back. It is called once, before the
// service hears anything, since the road is built from parts that need the service.
func (s *Service) Answering(a Answers) *Service {
	s.d.Answers = a
	return s
}

// answerFirst is a route whose line answers the one question its task waits on: its transaction ends before it claims
// anything, the road answers with no transaction held, and the route runs again to finish the line by what the road left.
type answerFirst struct {
	task domain.TaskID
	pick domain.SaidAnswer
	line domain.MessageData
}

func (a *answerFirst) Error() string {
	return fmt.Sprintf("the line answers ask %d of task %s, which is not decided yet", a.pick.Ask, a.task)
}

// hearThread passes a line said in a task's thread to the task, by the task's asks as they stand in tx. A line that
// answered an ask on an earlier pass finishes as that answer. A line that answers the one question of a task that takes
// an answer now ends the transaction, to be answered outside it, unless steer says the answer road refused it already.
// Any other line steers, as it does without the rule.
func (s *Service) hearThread(ctx context.Context, tx Tx, id domain.TaskID, line domain.MessageData, ended domain.Card, steer bool) (routed, error) {
	if s.d.Answers == nil {
		return s.hearSaid(ctx, tx, id, line, ended)
	}
	asks, err := tx.Asks(ctx, id)
	if err != nil {
		return routed{}, fmt.Errorf("asks of task %s: %w", id, err)
	}
	if a, ok := domain.AnsweredByLine(asks, line.ID); ok {
		return routed{outcome: fmt.Sprintf("answered ask %d of task %s", a.ID, id), answered: &heardLine{task: id, line: line}}, nil
	}
	t, err := tx.Load(ctx, id)
	if err != nil {
		return routed{}, fmt.Errorf("load task %s: %w", id, err)
	}
	if pick, ok := domain.AnswerOfSaid(asks, line.Text, t, t.Flow(s.d.Config.Answerable)); ok && !steer {
		return routed{}, &answerFirst{task: id, pick: pick, line: line}
	}
	return s.hearSaid(ctx, tx, id, line, ended)
}

// answered runs the road once for a route that answers first, with no transaction held, and routes the line again to
// finish it by what the road left: the answer this line gave, or a steer when the road refused it. A refusal while
// another decider claims the question leaves the line for the next pass, until ClaimWait after it was kept. An error that
// may have stored the answer leaves the line for the next pass, which finds it.
func (s *Service) answered(ctx context.Context, ev domain.InboundEvent, in domain.Inbound, pre read, first *answerFirst) (routed, error) {
	err := s.d.Answers.Answer(ctx, first.task, first.pick.Ask, first.pick.Words, first.line.By, first.line.ID)
	switch {
	case err == nil:
	case !errors.Is(err, domain.ErrRefused):
		return routed{}, fmt.Errorf("answer ask %d of task %s: %w", first.pick.Ask, first.task, err)
	case errors.Is(err, domain.ErrDecidingNow) && s.d.Clock.Now().Sub(ev.ReceivedAt) < ClaimWait:
		return routed{}, errClaimWait
	default:
		pre.steer = true
	}
	return s.saidTx(ctx, ev, in, pre)
}
