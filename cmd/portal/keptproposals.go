package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// keep keeps the proposal that build makes for t, a task a Try measures, and gives the answer to the call. The Try keeps
// it apart from the asks: no GitHub branch, no saved task, no ask, and the task does not wait. A repeated call of the
// key keeps nothing more and gets the same answer.
func (a asks) keep(ctx context.Context, t domain.Task, in domain.Ask, build func(domain.Task) (domain.KeptProposal, error)) (*domain.Ask, domain.Task, error) {
	p, err := build(t)
	if err != nil {
		return nil, domain.Task{}, err
	}
	p.Task, p.Key, p.Text = t.ID, in.Key, in.Text
	got, added, err := a.db.KeepProposal(ctx, p)
	if err != nil {
		return nil, domain.Task{}, fmt.Errorf("keep a proposal of %s: %w", t.ID, err)
	}
	if added {
		title, _, _ := strings.Cut(strings.TrimSpace(in.Text), "\n")
		if _, err := a.tasks.RecordNote(ctx, t.ID, "The Try kept a proposal: "+title); err != nil {
			return nil, domain.Task{}, fmt.Errorf("note the proposal kept for %s: %w", t.ID, err)
		}
	}
	answer := got.Answer()
	return &answer, domain.Task{}, nil
}

// keptOf is the proposal of a change of the home, or of the repository's settings when in holds a text of them, as a Try
// keeps it: the settings over the version the task started under, which is the text it runs.
func (a asks) keptOf(ctx context.Context, t domain.Task, in domain.Ask, files []domain.ProposedFile) (domain.KeptProposal, error) {
	if in.Spec == nil && a.home == nil {
		return domain.KeptProposal{}, errHomeNotOnForge
	}
	if in.Spec == nil {
		return domain.KeptProposal{Files: slices.Clone(files)}, nil
	}
	if a.repoSpecs == nil {
		return domain.KeptProposal{}, fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
	}
	cur, err := a.armRepoSpec(ctx, t)
	if err != nil {
		return domain.KeptProposal{}, err
	}
	text, err := a.checkedRepoSpec(ctx, cur, in)
	if err != nil {
		return domain.KeptProposal{}, err
	}
	return domain.KeptProposal{Spec: &domain.SpecChange{Base: cur.N, Text: text}}, nil
}

// keptSettings is the proposal of a change of the organisation settings as a Try keeps it: over the version the task
// started under, which is the text it runs.
func (a asks) keptSettings(ctx context.Context, t domain.Task, in domain.Ask) (domain.KeptProposal, error) {
	cur, err := a.armSettings(ctx, t)
	if err != nil {
		return domain.KeptProposal{}, err
	}
	text, err := a.checkedSettings(ctx, cur, in)
	if err != nil {
		return domain.KeptProposal{}, err
	}
	if err := hiddenRefusal(cur.Text, text); err != nil {
		return domain.KeptProposal{}, err
	}
	return domain.KeptProposal{Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: cur.N, Text: text}}, nil
}

// keptTaskSpec is the proposal of the task's spec as a Try keeps it: over the text the task runs, and with no version
// made for a task whose spec nobody stored. That text is the version the task started under, or for a task that runs
// a draft the draft, kept over the version it was made over.
func (a asks) keptTaskSpec(ctx context.Context, t domain.Task, in domain.Ask) (domain.KeptProposal, error) {
	var cur domain.StoredSpec
	var err error
	if t.DraftOf != "" {
		if cur, err = a.draftSpec(ctx, t); err == nil {
			err = a.keepsOpen(ctx, t)
		}
	} else if cur, err = a.armTaskSpec(ctx, t); err == nil {
		err = a.takesProposal(ctx, t, cur)
	}
	if err != nil {
		return domain.KeptProposal{}, err
	}
	text, err := a.checkedText(ctx, cur, in)
	if err != nil {
		return domain.KeptProposal{}, err
	}
	return domain.KeptProposal{Spec: &domain.SpecChange{File: cur.File, Base: cur.N, Text: text}}, nil
}

// armRepoSpec is the version of the repository's settings the task started under, which is the text it runs, and the
// newest one for a task with no lock yet.
func (a asks) armRepoSpec(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	if t.Lock == nil {
		return a.repoSpecs.Current(ctx, t.Repo) //nolint:wrapcheck // the service names the spec
	}
	n := t.Lock.RepoSpecVersion()
	if n == 0 {
		return domain.SettingsVersion{}, nil
	}
	return a.db.RepoSpecAt(ctx, t.Repo, n) //nolint:wrapcheck // the store names the version
}

// armSettings is the version of the organisation settings the task started under, which is the text it runs, and the
// newest one for a task with no lock yet.
func (a asks) armSettings(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	if a.settings == nil {
		return domain.SettingsVersion{}, fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoSettings)
	}
	if t.Lock == nil {
		return a.settings.Current(ctx) //nolint:wrapcheck // the service names the settings
	}
	n := t.Lock.SettingsVersion()
	if n == 0 {
		return domain.SettingsVersion{}, nil
	}
	return a.db.SettingsAt(ctx, n) //nolint:wrapcheck // the store names the version
}

// draftSpec is the draft text of the Try that started t, over the version the draft was made over, for a task that runs
// the draft.
func (a asks) draftSpec(ctx context.Context, t domain.Task) (domain.StoredSpec, error) {
	c, err := tryDraft(ctx, a.db, t)
	if err != nil {
		return domain.StoredSpec{}, err
	}
	return domain.StoredSpec{File: domain.SpecFileOf(t), SettingsVersion: domain.SettingsVersion{N: c.Base, Text: c.Text}}, nil
}

// armTaskSpec is the version of the task's spec it started under, which is the text it runs, and what a real proposal
// reads for a task with none stored.
func (a asks) armTaskSpec(ctx context.Context, t domain.Task) (domain.StoredSpec, error) {
	if t.SpecVersion == 0 {
		return a.taskSpecOf(ctx, t)
	}
	v, err := ownSpec(a.db)(ctx, t)
	if err != nil {
		return domain.StoredSpec{}, err
	}
	return domain.StoredSpec{File: domain.SpecFileOf(t), SettingsVersion: v}, nil
}
