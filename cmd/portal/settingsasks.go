package main

import (
	"context"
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
	save := func() error {
		note := fmt.Sprintf("Applied proposal #%d: %s", ask.ID, domain.FirstLine(ask.Text))
		_, err := a.settings.Save(ctx, domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by})
		return err //nolint:wrapcheck // the service names the settings
	}
	return a.decideTaskless(ctx, ask, answer, by, save, refusalWords{"the organisation settings", "the organisation settings now refuse"})
}

var errSettingsOfATask = fmt.Errorf("%w: a proposal of the organisation settings tied to a task cannot be decided yet", domain.ErrRefused)

// kindRefusal says why a portal cannot decide a proposal of the document ask changes, nil when it can.
func (a asks) kindRefusal(ask domain.Ask) error {
	switch ask.Spec.Kind() {
	case domain.RepoSpecKind:
		if a.repoSpecs == nil {
			return fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
		}
	case domain.SettingsKind:
		if !ask.Taskless() {
			return errSettingsOfATask
		}
		if a.settings == nil {
			return fmt.Errorf("%w: this portal keeps no organisation settings", domain.ErrRefused)
		}
	case domain.SavedTaskKind, domain.TaskSpecKind:
	}
	return nil
}
