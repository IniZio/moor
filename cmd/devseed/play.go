package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// clock reads the system time for the service the player drives.
type clock struct{}

func (clock) Now() time.Time { return time.Now().UTC() }

// player plays a task through its life one step at a time, through the task service and the store, so every row
// it writes is one a real runner and the portal would write. A step waits for wait paces before it acts.
type player struct {
	svc       *task.Service
	store     task.Store
	id        domain.TaskID
	repo      domain.Repo
	pace      time.Duration
	resultURL string
	runner    domain.RunnerID
	version   int
	// at is when a note is written, the system time when nil.
	at func() time.Time
}

type step struct {
	wait int
	do   func(context.Context, *player) error
}

// scripts are the sequences a person can play. Each starts a task, then takes it through set up and on.
var scripts = map[string][]step{
	"run":    append(setUp(), publish(6, "Added the wishlist button and checked it in the browser."), end(1)),
	"hold":   append(setUp(), step{wait: 600, do: func(context.Context, *player) error { return nil }}),
	"fail":   append(setUp(), step{wait: 5, do: harnessExits}),
	"review": append(setUp(), publish(6, "Five of five flows passed."), review(1), publish(6, "Four of five flows passed, one not tried."), delivered(2)),
	"ask": append(setUp(), step{wait: 1, do: keepLock}, ask("k1", "Which greeting does the README use?"), step{wait: 2, do: relaunched},
		ask("k2", "sharp 0.34 needs Node 20, and CI runs Node 18. Bump CI to Node 20, or skip sharp this time?", "Bump CI to Node 20", "Skip sharp"),
		step{wait: 1, do: answered}, propose("p1", "Keep what this run learned: CI runs Node 18, so sharp 0.34 needs the CI bump first."),
		publish(2, "Upgraded sharp as answered."), end(1)),
}

// askStore is what the ask script writes beside the task service: the task's lock and its agent's asks.
type askStore interface {
	KeepLock(ctx context.Context, id domain.TaskID, l domain.Lock) (*domain.Lock, error)
	AddAsk(ctx context.Context, a domain.Ask) (domain.Ask, error)
	SupersedeAsks(ctx context.Context, id domain.TaskID) (int64, error)
	Asks(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
}

func asker(p *player) (askStore, error) {
	s, ok := p.store.(askStore)
	if !ok {
		return nil, errors.New("this store keeps no asks")
	}
	return s, nil
}

func keepLock(ctx context.Context, p *player) error {
	s, err := asker(p)
	if err == nil {
		_, err = s.KeepLock(ctx, p.id, domain.Lock{Repos: []domain.LockRepo{{Repo: p.repo.String(), Commit: "5f0e2b1c4d"}}, Home: "4e1a9c2b7f", Runner: "886", Harness: "claude-code", Model: "claude-sonnet-4-5", Settings: "v1"})
	}
	return wrap("keep the lock", err)
}

func ask(key, text string, options ...string) step {
	return step{wait: 1, do: func(ctx context.Context, p *player) error {
		s, err := asker(p)
		if err == nil {
			_, err = s.AddAsk(ctx, domain.Ask{Task: p.id, Key: key, Kind: domain.AskQuestion, Text: text, Options: options})
		}
		if err == nil {
			_, err = p.svc.Asked(ctx, p.id)
		}
		return wrap("ask", err)
	}}
}

func propose(key, text string) step {
	return step{wait: 1, do: func(ctx context.Context, p *player) error {
		s, err := asker(p)
		if err == nil {
			_, err = s.AddAsk(ctx, domain.Ask{
				Task: p.id, Key: key, Kind: domain.AskPropose, Text: text,
				Branch: "moor/task-" + string(p.id) + "-" + key, Change: "https://github.com/example-org/team-home/pull/12",
			})
		}
		return wrap("propose", err)
	}}
}

// relaunched stores what a relaunch of an older desk left: the open asks but a proposal superseded, and one superseded
// row of the task's stream for each.
func relaunched(ctx context.Context, p *player) error {
	s, err := asker(p)
	var list []domain.Ask
	if err == nil {
		list, err = s.Asks(ctx, p.id)
	}
	if err == nil {
		_, err = s.SupersedeAsks(ctx, p.id)
	}
	for _, x := range list {
		if err == nil && !x.Answered && !x.Superseded && x.Kind != domain.AskPropose {
			_, err = p.svc.RecordAsk(ctx, p.id, domain.AskDataOf(x, domain.AskSuperseded))
		}
	}
	return wrap("relaunch", err)
}

// answered waits until a person answers the last ask on the Run page, as the agent's session would.
func answered(ctx context.Context, p *player) error {
	s, err := asker(p)
	for err == nil {
		var list []domain.Ask
		if list, err = s.Asks(ctx, p.id); err == nil && len(list) > 0 && list[len(list)-1].Answered {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("stopped: %w", ctx.Err())
		case <-time.After(p.pace):
		}
	}
	return wrap("wait for the answer", err)
}

func setUp() []step {
	return []step{
		{wait: 2, do: slotTaken},
		{wait: 2, do: note(domain.PhaseDesk, "build-1")},
		{wait: 2, do: note(domain.PhaseBox, "box:dev")},
		{wait: 1, do: note(domain.PhaseSettings, "v1, 6 rules, 3 credentials")},
		{wait: 1, do: note(domain.PhaseCheckout, "main at 5f0e2b1")},
		{wait: 1, do: note(domain.PhasePrompt, "")},
		{wait: 0, do: partsUp},
	}
}

func slotTaken(ctx context.Context, p *player) error {
	_, err := p.svc.Report(ctx, p.id, task.Report{Kind: task.SlotTaken, Runner: p.runner})
	return wrap("slot taken", err)
}

func partsUp(ctx context.Context, p *player) error {
	_, err := p.svc.Report(ctx, p.id, task.Report{Kind: task.PartsUp, Run: 1})
	return wrap("parts up", err)
}

func harnessExits(ctx context.Context, p *player) error {
	_, err := p.svc.Report(ctx, p.id, task.Report{Kind: task.HarnessExited, Run: 1})
	return wrap("harness exited", err)
}

func note(phase, detail string) func(context.Context, *player) error {
	return func(ctx context.Context, p *player) error { return p.appendNote(ctx, domain.NoteText(phase, detail)) }
}

func review(wait int) step { return step{wait: wait, do: note(domain.PhaseReview, "")} }

func publish(wait int, line string) step {
	return step{wait: wait, do: func(ctx context.Context, p *player) error {
		p.version++
		_, err := p.svc.Publish(ctx, p.id, task.PublishInput{Line: line, EntryURL: p.resultURL, Digest: fmt.Sprintf("v%d-%s", p.version, p.id)})
		return wrap("publish", err)
	}}
}

func end(wait int) step {
	return step{wait: wait, do: func(ctx context.Context, p *player) error {
		_, err := p.svc.End(ctx, p.id)
		return wrap("end", err)
	}}
}

func delivered(wait int) step {
	return step{wait: wait, do: func(ctx context.Context, p *player) error {
		in := task.DeliveredInput{Target: "pull request #90", ExternalID: "c-1", Version: p.version}
		_, err := p.svc.Delivered(ctx, p.id, in)
		return wrap("delivered", err)
	}}
}

// appendNote writes one note row, in a write of its own, since the service has no call for a note.
func (p *player) appendNote(ctx context.Context, text string) error {
	return p.appendRow(ctx, domain.KindNote, domain.NoteData{Text: text})
}

// appendRow writes one row of a kind the service has no call for.
func (p *player) appendRow(ctx context.Context, kind domain.EventKind, d any) error {
	for range 5 {
		t, err := p.store.Load(ctx, p.id)
		if err != nil {
			return wrap("load task", err)
		}
		data, err := json.Marshal(d)
		if err != nil {
			return wrap("encode row", err)
		}
		t.LastSeq++
		row := domain.EventRow{Task: p.id, Seq: t.LastSeq, At: p.when(), Kind: kind, Data: data}
		if _, err = p.store.Save(ctx, domain.TaskWrite{Task: t, Events: []domain.EventRow{row}}); !errors.Is(err, domain.ErrStaleVersion) {
			return wrap("save row", err)
		}
	}
	return errors.New("save row: another writer kept getting in first")
}

func (p *player) when() time.Time {
	if p.at != nil {
		return p.at()
	}
	return time.Now().UTC()
}

func wrap(what string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// play runs the named script on the task, pausing between steps.
func (p *player) play(ctx context.Context, name string) error {
	steps, ok := scripts[name]
	if !ok {
		return fmt.Errorf("no script %q, the scripts are run, hold, fail, review and ask", name)
	}
	p.version = 0
	for _, s := range steps {
		select {
		case <-ctx.Done():
			return fmt.Errorf("stopped: %w", ctx.Err())
		case <-time.After(time.Duration(s.wait) * p.pace):
		}
		if err := s.do(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// start makes the task a script plays: a person's for most, and for review one that a pull request event started,
// with a review prompt, so the Review and Answer parts have something to show.
func (p *player) start(ctx context.Context, name string, by string, prompt string) error {
	if name != "review" {
		_, err := p.svc.StartByPerson(ctx, task.StartInput{ID: p.id, Repo: p.repo, Prompt: prompt, By: domain.Person(by)})
		return wrap("start", err)
	}
	_, err := p.svc.StartByEvent(ctx, task.EventInput{
		ID: p.id, Repo: p.repo, Spec: domain.Spec{Name: "PR evidence", File: "tasks/pr-evidence.yaml"},
		Event:  domain.Event{Source: "github", Group: domain.EventGroup("pr-" + string(p.id)), Rev: domain.Revision("rev-" + string(p.id))},
		Prompt: prompt, ReviewPrompt: "Check your page against the check list.\nFix what fails, then publish again.", CancelInProgress: true,
	})
	return wrap("start", err)
}
