package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// boxing gives a the Box lines its agents propose a change of.
func (a asks) boxing(b boxSpecs) asks {
	a.boxes = b
	return a
}

// ProposeBox changes the lines of the Box task id works in as in.Spec says: at once, saved by its agent, when they give
// no more access, else as an ask only the Box's maker applies. With no in.Spec it reads them.
func (a asks) ProposeBox(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.BoxProposal, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.BoxProposal{}, err
	}
	key, err := a.boxes.proposedIn(ctx, t)
	if err != nil {
		return domain.BoxProposal{}, err
	}
	cur, err := newestLines(ctx, a.db, key)
	if err != nil || in.Spec == nil {
		return domain.BoxProposal{Version: cur.N, Text: cur.Text}, err
	}
	if err := a.keepsOpen(ctx, t, domain.BoxSpecFile(key)); err != nil {
		return domain.BoxProposal{}, err
	}
	text, more, err := a.boxes.proposed(ctx, key, cur, in)
	switch {
	case err != nil:
		return domain.BoxProposal{}, err
	case text == cur.Text:
		return domain.BoxProposal{Version: cur.N}, nil
	case !more:
		note := fmt.Sprintf("Narrowed by the agent of task %s: %s", t.ID, domain.FirstLine(in.Text))
		v, err := a.boxes.saveLines(ctx, domain.BoxAgent, key, cur.N, text, note, domain.BoxGrantRefusalOnLastReach)
		return domain.BoxProposal{Version: v.N, Saved: err == nil}, boxRefusal(err)
	}
	got, err := a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		return &domain.SpecChange{File: domain.BoxSpecFile(key), Base: cur.N, Text: text}, nil
	})
	return domain.BoxProposal{Ask: got, Version: cur.N}, err
}

// decideBox applies a proposal of a Box's lines as the version after its base, or drops it, by the Box's maker alone.
func (a asks) decideBox(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person) (domain.Ask, error) {
	if answer != domain.ApplyAnswer && answer != domain.DropAnswer {
		return ask, fmt.Errorf("ask %d of %s: %w: answer %s or %s", ask.ID, ask.Task, domain.ErrRefused, domain.ApplyAnswer, domain.DropAnswer)
	}
	if err := a.boxes.makerOf(ctx, by, ask.Spec.BoxKey()); err != nil {
		return ask, fmt.Errorf("ask %d of %s: %w: %w", ask.ID, ask.Task, domain.ErrRefused, err)
	}
	if answer == domain.DropAnswer {
		return a.answerSpec(ctx, t, ask, answer, ask.Decided(answer, ask.Spec.Base, domain.AppliedReach{}), by)
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	saving, cancel := context.WithTimeout(w, a.limits.saving())
	defer cancel()
	note := fmt.Sprintf("Applied ask #%d of task #%s: %s", ask.ID, ask.Task, domain.FirstLine(ask.Text))
	v, err := a.boxes.saveLines(saving, by, ask.Spec.BoxKey(), ask.Spec.Base, ask.Spec.Text, note, domain.BoxGrantRefusal)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
		return a.staleSpec(ctx, t, ask, stale, by)
	case err != nil:
		return ask, boxRefusal(saveOutcome(saving, ask, err))
	}
	got, err := a.answerSpec(ctx, t, ask, answer, ask.Decided(answer, v.N, domain.AppliedReach{}), by)
	return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", v.N), err)
}

// proposedIn is the key of the Box t works in, the held Box or its own, when a person made it.
func (s boxSpecs) proposedIn(ctx context.Context, t domain.Task) (domain.TaskID, error) {
	if t.Measured() {
		return "", fmt.Errorf("%w: a task a Try measures changes no Box's lines", domain.ErrRefused)
	}
	maker := t.StartedBy
	if t.InBox != "" {
		b, err := s.db.BoxByKey(ctx, t.InBox)
		if err != nil {
			return "", err //nolint:wrapcheck // the store names the Box
		}
		maker = b.Owner
	}
	if maker == "" || maker.Kind() == domain.PersonEvent {
		return "", fmt.Errorf("%w: %s", domain.ErrRefused, domain.EventBoxRefusal)
	}
	return t.BoxKey(), nil
}

// proposed is the text a proposal over cur of the lines of the Box of key gives once it passes the checks of a save,
// and whether it gives more access than cur, a host or a GitHub grant. Stored lines that no longer read count as giving less.
func (s boxSpecs) proposed(ctx context.Context, key domain.TaskID, cur domain.SettingsVersion, in domain.Ask) (string, bool, error) {
	text, err := proposedText(cur.Text, in, yamlfile.ApplyEdits)
	if err != nil {
		return "", false, err
	}
	if err := boxRefusal(s.check(ctx, key, text, domain.BoxGrantRefusalOnLastReach)); err != nil {
		return "", false, err
	}
	if err := hiddenRefusal(cur.Text, text); err != nil {
		return "", false, err
	}
	was, err := yamlfile.ParseBoxSpec([]byte(cur.Text))
	now, _ := yamlfile.ParseBoxSpec([]byte(text))
	return text, err != nil || len(domain.HostsMore(was.Hosts, now.Hosts)) > 0 || domain.GrantsMore(was.Forge, now.Forge), nil
}

// boxRefusal is err, a save of a Box's lines, as the sentence an agent or a person reads.
func boxRefusal(err error) error {
	var invalid *domain.InvalidSettingsError
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid):
		var unread unreadLines
		example := ""
		if errors.As(err, &unread) {
			example = "; lines look like:\n" + domain.BoxLinesExample
		}
		return fmt.Errorf("%w: the proposed lines have problems: %s%s", domain.ErrRefused, problemsLine(invalid.Problems), example)
	case errors.As(err, &stale):
		return fmt.Errorf("%w: this Box's lines moved on to v%d first, so nothing changed: propose again", domain.ErrRefused, stale.Newest)
	}
	return err
}
