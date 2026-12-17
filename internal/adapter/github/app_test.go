package github_test

import (
	"context"
	"testing"
)

func TestAppSlugIsWhatGitHubCallsTheApp(t *testing.T) {
	r := newRig(t)
	got, err := r.adapter.AppSlug(context.Background())
	if err != nil || got != "moor-fake" {
		t.Fatalf("the default slug: %q, %v", got, err)
	}
	r.fake.SetApp("oursky-moor", "Oursky Moor")
	if got, err := r.adapter.AppSlug(context.Background()); err != nil || got != "oursky-moor" {
		t.Fatalf("the set slug: %q, %v", got, err)
	}
	if n := r.fake.Count("GET", "/app"); n < 2 {
		t.Errorf("calls %d", n)
	}
}
