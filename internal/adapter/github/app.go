package github

import (
	"context"
	"fmt"
)

// slugOf is the App's slug, read once and then kept, since a slug does not change.
func (a *Adapter) slugOf(ctx context.Context) (string, error) {
	a.slugMu.Lock()
	defer a.slugMu.Unlock()
	if a.slug != "" {
		return a.slug, nil
	}
	slug, err := a.AppSlug(ctx)
	if err == nil {
		a.slug = slug
	}
	return slug, err
}

// AppSlug is the App's public name, the last part of its page github.com/apps/<slug>, which GET /app tells the App
// itself. It makes no retry and keeps no answer.
func (a *Adapter) AppSlug(ctx context.Context) (string, error) {
	app, _, err := a.apps.Apps.Get(ctx, "")
	if err != nil {
		return "", fmt.Errorf("read the App: %w", err)
	}
	if app.GetSlug() == "" {
		return "", fmt.Errorf("read the App: GitHub gave it no slug")
	}
	return app.GetSlug(), nil
}
