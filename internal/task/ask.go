package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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

// RecordTranscript adds the rows a harness's own log tells to the task's stream. A message or a plan is written once
// by its source id and a tool call once for each status it reaches, so a second read of the log adds nothing. It
// changes nothing else of the task.
func (s *Service) RecordTranscript(ctx context.Context, id domain.TaskID, rows []domain.TranscriptRow) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, _ env, t domain.Task) (decision, error) {
		d := decision{task: t}
		seen := map[string]bool{}
		for _, r := range rows {
			data, match, err := transcribed(r)
			if err != nil {
				return decision{}, err
			}
			key := string(r.Kind) + string(match)
			if seen[key] {
				continue
			}
			seen[key] = true
			have, err := s.store.HasRow(ctx, t.ID, r.Kind, match)
			if err != nil {
				return decision{}, fmt.Errorf("look for a row of %s: %w", t.ID, err)
			}
			if !have {
				d.rows = append(d.rows, row{r.Kind, data})
			}
		}
		return d, nil
	})
}

// transcribed is the typed data of a row from a log and the fields that tell it from another: its source id, and a
// tool call's status.
func transcribed(r domain.TranscriptRow) (any, json.RawMessage, error) {
	var data any
	var id, status string
	var err error
	switch r.Kind {
	case domain.KindMessage:
		var d domain.MessageData
		err = json.Unmarshal(r.Data, &d)
		data, id = d, d.ID
	case domain.KindTool:
		var d domain.ToolData
		err = json.Unmarshal(r.Data, &d)
		data, id, status = d, d.ID, d.Status
	case domain.KindPlan:
		var d domain.PlanData
		err = json.Unmarshal(r.Data, &d)
		data, id = d, d.ID
	default:
		err = errors.New("not a row a log tells")
	}
	if err == nil && id == "" {
		err = errors.New("no source id")
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: transcript row %s: %w", ErrBadInput, r.Kind, err)
	}
	match := map[string]string{"id": id}
	if status != "" {
		match["status"] = status
	}
	b, err := json.Marshal(match)
	if err != nil {
		return nil, nil, fmt.Errorf("transcript row %s: %w", r.Kind, err)
	}
	return data, b, nil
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
