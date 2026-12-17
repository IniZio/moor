package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
)

// slugRetry is how long a failed read of the App's public name is not tried again.
const slugRetry = time.Minute

// appSlug is the App's public name as GitHub gave it, kept while the adapter is the same, so a new App asks again.
type appSlug struct {
	of    *github.Adapter
	slug  string
	tried time.Time
}

// Slug is the settings' App's public name, which GET /app tells the App. It asks once per App, and again a minute after
// a failure. It is empty while GitHub cannot say, and the screens then leave out the link.
func (g *githubApp) Slug(ctx context.Context) string {
	a, err := g.adapter(ctx)
	if err != nil {
		return ""
	}
	g.mu.Lock()
	cur := g.name
	g.mu.Unlock()
	if cur.of == a && (cur.slug != "" || time.Since(cur.tried) < slugRetry) {
		return cur.slug
	}
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	slug, err := a.AppSlug(ctx)
	if err != nil {
		slog.Warn("read the GitHub App's public name", "error", err)
	}
	g.mu.Lock()
	g.name = appSlug{of: a, slug: slug, tried: time.Now()}
	g.mu.Unlock()
	return slug
}
