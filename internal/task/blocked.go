package task

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// blockCleared is the detail of the note that says the agent is ready again.
const blockCleared = "cleared"

// CurrentBlock is the screen the task's newest needs-a-person note holds. held is false when the task has none, or its
// last one cleared.
func CurrentBlock(ctx context.Context, events Events, id domain.TaskID) (screen string, held bool, err error) {
	screen, _, held, err = newestBlock(ctx, events, id)
	return screen, held, err
}

// HeldSince is when the task's newest needs-a-person note came while its agent still waits at that prompt, and false
// when it waits at none.
func HeldSince(ctx context.Context, events Events, id domain.TaskID) (since time.Time, held bool, err error) {
	_, since, held, err = newestBlock(ctx, events, id)
	return since, held, err
}

func newestBlock(ctx context.Context, events Events, id domain.TaskID) (screen string, at time.Time, held bool, err error) {
	r, found, err := events.NewestNote(ctx, id, domain.PhaseNeedsPerson)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("block of %s: %w", id, err)
	}
	var n domain.NoteData
	if !found || json.Unmarshal(r.Data, &n) != nil {
		return "", time.Time{}, false, nil
	}
	_, detail := domain.NotePhase(n.Text)
	return detail, r.At, detail != blockCleared, nil
}

// blocked notes the screen of an agent that waits for a person, and that it is ready again, each when it changes what
// the task's notes hold, so a session line the runner sends again adds nothing. A dialog shows the agent of a thread's task in
// a turn, so it ends the wait for that turn as a working line does.
func (s *Service) blocked(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	was, held, err := CurrentBlock(ctx, s.store, t.ID)
	if err != nil {
		return decision{}, err
	}
	detail := r.Text
	switch {
	case !t.State.Live() && t.State != domain.Done:
		return decision{task: t}, nil
	case detail == "" && !held, detail != "" && held && detail == was:
		return decision{task: t}, nil
	case detail == "":
		detail = blockCleared
	}
	if t, err = stuckFrom(ctx, e, t, !held && detail != blockCleared); err != nil {
		return decision{}, err
	}
	if e.awaitsTurn(t) {
		t.IdleUntil = time.Time{}
	}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseNeedsPerson, detail)}}}}, nil
}

// stuckFrom starts the time a running task may wait at a terminal prompt nobody can be told of, when the prompt comes,
// and clears it when the prompt goes. A task someone can be told of waits as long as it may run.
func stuckFrom(ctx context.Context, e env, t domain.Task, came bool) (domain.Task, error) {
	if !came {
		t.StuckUntil = time.Time{}
		return t, nil
	}
	if t.State != domain.Running || e.cfg.StuckLimit <= 0 {
		return t, nil
	}
	told, err := e.told(ctx, t)
	if err == nil && !told {
		t.StuckUntil = e.now.Add(e.cfg.StuckLimit)
	}
	return t, err
}

// told tells whether anyone can be told of t's terminal prompt.
func (e env) told(ctx context.Context, t domain.Task) (bool, error) {
	var w map[domain.Person]domain.Watches
	if e.cfg.Watches != nil {
		var err error
		if w, err = e.cfg.Watches(ctx); err != nil {
			return false, fmt.Errorf("read who watches %s: %w", t.ID, err)
		}
	}
	return domain.CanBeTold(t, domain.Audience{Watches: w}), nil
}
