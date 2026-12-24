package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// proposable is what differs between the documents a person's agent proposes a change of with no task: how to read its
// newest version, and how to check a proposal over it and give the text it would keep.
type proposable struct {
	newest  func(ctx context.Context) (domain.SettingsVersion, error)
	checked func(ctx context.Context, cur domain.SettingsVersion, in domain.Ask) (string, error)
}

// proposableOf is the document a proposal with no task over file changes.
func (a asks) proposableOf(file string) (proposable, error) {
	switch domain.SpecKindOf(file) {
	case domain.SavedTaskKind:
		return a.savedTask(file), nil
	case domain.SettingsKind:
		if a.settings == nil {
			return proposable{}, fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoSettings)
		}
		return a.organisationSettings(), nil
	case domain.RepoSpecKind, domain.TaskSpecKind:
	}
	return proposable{}, fmt.Errorf("%w: a proposal with no task changes a saved task or the organisation settings, not %s", domain.ErrRefused, file)
}

func (a asks) savedTask(file string) proposable {
	return proposable{
		newest: func(ctx context.Context) (domain.SettingsVersion, error) {
			cur, err := a.taskSpecs.Current(ctx, file)
			if err == nil && cur.Text == "" {
				err = fmt.Errorf("%w: no saved task is named %q", domain.ErrRefused, domain.SavedName(file))
			}
			return cur, err
		},
		checked: func(ctx context.Context, cur domain.SettingsVersion, in domain.Ask) (string, error) {
			return a.checkedText(ctx, domain.StoredSpec{File: file, SettingsVersion: cur}, in)
		},
	}
}

func (a asks) organisationSettings() proposable {
	return proposable{newest: a.settings.Current, checked: a.checkedSettings}
}

// newestSettings is the newest version of the organisation settings, which a proposal is made over.
func (a asks) newestSettings(ctx context.Context) (domain.SettingsVersion, error) {
	if a.settings == nil {
		return domain.SettingsVersion{}, fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoSettings)
	}
	return a.settings.Current(ctx) //nolint:wrapcheck // the service names the settings
}

// checkedSettings is the text a proposal over cur gives once it passes the checks of a save, as a save would store it.
func (a asks) checkedSettings(_ context.Context, cur domain.SettingsVersion, in domain.Ask) (string, error) {
	text, err := proposedText(cur.Text, in, yamlfile.ApplyEdits)
	if err != nil {
		return "", err
	}
	stored, problems, err := a.settings.Stored(text)
	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // the service names the settings
	case len(problems) > 0:
		return "", fmt.Errorf("%w: the organisation settings refuse the proposed text: %s", domain.ErrRefused, problemsLine(problems))
	case stored == cur.Text:
		return "", fmt.Errorf("%w: the proposed organisation settings are the same as v%d", domain.ErrRefused, cur.N)
	}
	return stored, nil
}

// ProposeTaskless keeps a person's agent's proposal of a saved task or of the organisation settings as an ask with no
// task. Its key holds the version it is over, so the same call over a newer version is a new ask.
func (a asks) ProposeTaskless(ctx context.Context, in domain.Ask) (domain.Ask, error) {
	doc, err := a.proposableOf(in.Spec.File)
	if err != nil {
		return domain.Ask{}, err
	}
	cur, err := doc.newest(ctx)
	if err != nil {
		return domain.Ask{}, err
	}
	in.Key = keyOver(in.Key, cur.N)
	list, err := a.db.Asks(ctx, "")
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the store names the ask
	}
	if i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.Key == in.Key }); i >= 0 {
		return list[i], nil
	}
	text, err := doc.checked(ctx, cur, in)
	if err != nil {
		return domain.Ask{}, err
	}
	if err := hiddenRefusal(cur.Text, text); err != nil {
		return domain.Ask{}, err
	}
	in.Task = ""
	in.Spec, in.SpecEdits = &domain.SpecChange{File: in.Spec.File, Base: cur.N, Text: text}, nil
	return a.raise(ctx, in)
}
