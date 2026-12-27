package main

import (
	"context"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// answerRoad is the portal's answer route: the one every answer of an ask takes, whatever surface a person gave it on.
type answerRoad interface {
	Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error)
}

// saidAnswers lets a line said in a thread answer through the portal's answer route, which keeps the line on the answer.
type saidAnswers struct{ road answerRoad }

func (s saidAnswers) Answer(ctx context.Context, id domain.TaskID, ask int64, words string, by domain.Person, line string) error {
	_, err := s.road.Answer(store.AnswerFromLine(ctx, line), id, ask, words, by, domain.Sight{})
	return err //nolint:wrapcheck // the answer route names the ask
}
