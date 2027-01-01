package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// saving gives a the organisation settings its Apply of a proposal of them saves to.
func (a asks) saving(svc *settings.Service) asks {
	a.settings = svc
	return a
}

// decideSettings applies a proposal of the organisation settings as the version after its base, saved by the person
// who applied it, or drops it. No agent waits on it.
func (a asks) decideSettings(ctx context.Context, ask domain.Ask, answer string, by domain.Person) (domain.Ask, error) {
	save := func(ctx context.Context) (afterSave, error) {
		note := fmt.Sprintf("Applied proposal #%d: %s", ask.ID, domain.FirstLine(ask.Text))
		_, err := a.settings.Save(ctx, domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by})
		return tellNothing, err //nolint:wrapcheck // the service names the settings
	}
	return a.decideTaskless(ctx, ask, answer, by, save, settingsWords)
}

var settingsWords = refusalWords{"the organisation settings", "the organisation settings now refuse"}

// applySettings saves the settings a proposal of task's agent holds as the version after its base, by the person who
// applied it. A check that now refuses the text refuses the Apply in the words decideSettings gives.
func (a asks) applySettings(ctx context.Context, ask domain.Ask, by domain.Person) error {
	note := fmt.Sprintf("Applied proposal #%d of task #%s: %s", ask.ID, ask.Task, domain.FirstLine(ask.Text))
	_, err := a.settings.Save(ctx, domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by})
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return settingsWords.refused(invalid)
	}
	return err //nolint:wrapcheck // the service names the settings
}

// kindRefusal says why a portal cannot decide a proposal of the document ask changes, nil when it can.
func (a asks) kindRefusal(ask domain.Ask) error {
	switch ask.Spec.Kind() {
	case domain.RepoSpecKind:
		if a.repoSpecs == nil {
			return fmt.Errorf("%w: this portal keeps no repository settings", domain.ErrRefused)
		}
	case domain.SettingsKind:
		if a.settings == nil {
			return fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoSettings)
		}
	case domain.BoxKind:
		if a.boxes.db == nil {
			return fmt.Errorf("%w: this portal keeps no Box's lines", domain.ErrRefused)
		}
	case domain.SavedTaskKind, domain.TaskSpecKind:
	}
	return nil
}
