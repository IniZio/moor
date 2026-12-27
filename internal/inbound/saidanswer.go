package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// Answers is the portal's road to answer a task's ask, the one a person's answer in the portal takes, with the asks it
// answers. Answer refuses with domain.ErrRefused an ask that is answered already or a task that no longer waits.
type Answers interface {
	Asks(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
	Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error)
}

// Answering gives the service the road a said line answers by, and gives the service back. It is called once, before the
// service hears anything, since the road is built from parts that need the service.
func (s *Service) Answering(a Answers) *Service {
	s.d.Answers = a
	return s
}

// hearThread passes a line said in a task's thread to the task: as the answer to the one question the task waits on when
// the rule says it is, otherwise as a steer. A road that refuses the answer, since another person answered a moment ago
// or the task waits no more, leaves the line to steer, so a person's words are never lost and nothing is shown.
func (s *Service) hearThread(ctx context.Context, tx Tx, id domain.TaskID, line domain.MessageData, ended domain.Card) (routed, error) {
	out, answered, err := s.answerWith(ctx, id, line)
	if err != nil || answered {
		return out, err
	}
	return s.hearSaid(ctx, tx, id, line, ended)
}

// answerWith answers the task's one open question with the line, through the road a person's answer in the portal takes,
// and says whether it did. A line that does not answer, and an ask the road refuses, are not an error: the line steers.
func (s *Service) answerWith(ctx context.Context, id domain.TaskID, line domain.MessageData) (routed, bool, error) {
	if s.d.Answers == nil {
		return routed{}, false, nil
	}
	asks, err := s.d.Answers.Asks(ctx, id)
	if err != nil {
		s.d.Log.Warn("the asks of a thread's task were not read, so its line steers", "task", id, "err", err)
		return routed{}, false, nil
	}
	pick, ok := domain.AnswerOfSaid(asks, line.Text)
	if !ok {
		return routed{}, false, nil
	}
	_, err = s.d.Answers.Answer(ctx, id, pick.Ask, pick.Words, line.By, domain.Sight{})
	switch {
	case errors.Is(err, domain.ErrRefused):
		return routed{}, false, nil
	case err != nil:
		return routed{}, false, fmt.Errorf("answer ask %d of task %s: %w", pick.Ask, id, err)
	}
	return routed{outcome: fmt.Sprintf("answered ask %d of task %s", pick.Ask, id), answered: &heardLine{task: id, line: line}}, true, nil
}
