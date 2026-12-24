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
			data, fresh, err := s.unseen(ctx, t.ID, r, seen)
			if err != nil {
				return decision{}, err
			}
			if fresh {
				d.rows = append(d.rows, row{r.Kind, data})
			}
		}
		return d, nil
	})
}

// unseen is the typed data of a row from a log, and whether neither the batch nor the task holds it yet.
func (s *Service) unseen(ctx context.Context, id domain.TaskID, r domain.TranscriptRow, seen map[string]bool) (any, bool, error) {
	data, match, err := transcribed(r)
	key := string(r.Kind) + string(match)
	if err != nil || seen[key] {
		return nil, false, err
	}
	seen[key] = true
	have, err := s.store.HasRow(ctx, id, r.Kind, match)
	if err != nil {
		return nil, false, fmt.Errorf("look for a row of %s: %w", id, err)
	}
	return data, !have, nil
}

// transcribers read the data of each kind of row a log tells: its typed form, its source id, and a tool call's status.
var transcribers = map[domain.EventKind]func(json.RawMessage) (data any, id, status string, err error){
	domain.KindMessage: func(b json.RawMessage) (any, string, string, error) {
		return decoded(b, func(d domain.MessageData) (string, string) { return d.ID, "" })
	},
	domain.KindTool: func(b json.RawMessage) (any, string, string, error) {
		return decoded(b, func(d domain.ToolData) (string, string) { return d.ID, d.Status })
	},
	domain.KindPlan: func(b json.RawMessage) (any, string, string, error) {
		return decoded(b, func(d domain.PlanData) (string, string) { return d.ID, "" })
	},
}

func decoded[D any](b json.RawMessage, key func(D) (id, status string)) (any, string, string, error) {
	var d D
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, "", "", fmt.Errorf("decode: %w", err)
	}
	id, status := key(d)
	return d, id, status, nil
}

// transcribed is the typed data of a row from a log and the fields that tell it from another: its source id, and a
// tool call's status.
func transcribed(r domain.TranscriptRow) (any, json.RawMessage, error) {
	read, ok := transcribers[r.Kind]
	if !ok {
		return nil, nil, fmt.Errorf("%w: a %s row is not one a log tells", ErrBadInput, r.Kind)
	}
	data, id, status, err := read(r.Data)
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

// AsksSuperseded moves a waiting task back to running once its agent was relaunched and its open asks closed. No route
// calls it now: the dev seed and the tests use it to leave a task as a relaunch of an older desk did.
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
