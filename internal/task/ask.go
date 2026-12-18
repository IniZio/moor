package task

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// Asked moves a task whose agent asked a person to waiting. A repeat while it waits changes nothing.
func (s *Service) Asked(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.Asked, settled: []domain.State{domain.Waiting}, reason: "asked a person"})
	})
}

// RecordAsk adds the row of an ask's change to the task's stream, which the state moves alone do not tell.
func (s *Service) RecordAsk(ctx context.Context, id domain.TaskID, d domain.AskData) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindAsk, d}}}, nil
	})
}

// RecordMessage adds a line of the conversation to the task's stream. It changes nothing else of the task.
func (s *Service) RecordMessage(ctx context.Context, id domain.TaskID, d domain.MessageData) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindMessage, d}}}, nil
	})
}

// AsksSuperseded moves a waiting task back to running once its agent was relaunched and its open asks closed.
func (s *Service) AsksSuperseded(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.Answered, settled: []domain.State{domain.Running}, reason: "agent relaunched, its open ask superseded"})
	})
}

// Answered moves a waiting task back to running once a person answered its last open ask. While open asks stay, it
// only refuses a task that takes no answer, and the task keeps waiting.
func (s *Service) Answered(ctx context.Context, id domain.TaskID, by domain.Person, open int) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		d, err := e.run(t, op{signal: domain.Answered, settled: []domain.State{domain.Running}, reason: "answered by " + string(by)})
		if err != nil || open == 0 {
			return d, err
		}
		return decision{task: t}, nil
	})
}
