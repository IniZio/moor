package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// answerRoad is the portal's answer route: the one every answer of an ask takes, whatever surface a person gave it on.
type answerRoad interface {
	Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error)
}

// saidAnswers lets a line said in a thread answer through the portal's answer route.
type saidAnswers struct {
	db   *store.Store
	road answerRoad
}

func (s saidAnswers) Asks(ctx context.Context, id domain.TaskID) ([]domain.Ask, error) {
	list, err := s.db.Asks(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("asks of %s: %w", id, err)
	}
	return list, nil
}

func (s saidAnswers) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	return s.road.Answer(ctx, id, ask, answer, by, sight) //nolint:wrapcheck // the answer route names the ask
}
