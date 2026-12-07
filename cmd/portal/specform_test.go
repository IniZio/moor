package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTheSavedTaskFormKeepsWhatItDoesNotShow(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.as(homeWriter).call(get("", "/task-specs/dependency-check")).has(t, http.StatusOK, "Edit as YAML", `name="prompt"`, "Check the dependencies.")
	v, err := r.app.store().TaskSpecAt(context.Background(), depFile, 1)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"form": {"1"}, "base": {"1"}, "prompt": {"Check the dependencies again."}, "on": {"schedule"}, "cron": {"0 6 * * 1"},
		"repo": {"example-org/shop-web"}, "access": {"push", "pull_request"},
	}
	r.as(homeWriter).call(req{method: http.MethodPut, path: "/api/task-specs/dependency-check", form: form}).has(t, http.StatusOK)
	saved, err := r.app.store().TaskSpecAt(context.Background(), depFile, 2)
	want := strings.Replace(v.Text, "Check the dependencies.", "Check the dependencies again.", 1)
	if err != nil || saved.Text != want {
		t.Fatalf("v2, %v:\n%s\nwant:\n%s", err, saved.Text, want)
	}
}
