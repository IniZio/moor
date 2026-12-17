package github

import (
	"context"
	"fmt"
)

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
