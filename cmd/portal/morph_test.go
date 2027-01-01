package main

import (
	"net/http"
	"testing"
)

func TestTheLiveRegionsRedrawByMorphSoAPersonKeepsWhatTheyDidThere(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.seedRun("7")
	a.do(get("Mia", "/tasks/7")).has(t, http.StatusOK, `<body hx-ext="morph" hx-boost="true">`, `sse-swap="page" hx-swap="morph:innerHTML"`, `src="/static/idiomorph-ext.min.js"`, `src="/static/morph.js"`)
	a.do(get("Mia", "/tasks")).has(t, http.StatusOK, `hx-trigger="sse:tasks, task-started from:body"`, `hx-swap="morph:innerHTML"`, `id="row-7"`)
	a.do(get("Mia", "/inbox")).has(t, http.StatusOK, `hx-swap="morph:outerHTML"`)
	a.do(get("Mia", "/hosts")).has(t, http.StatusOK, `hx-swap="morph:innerHTML"`)
	a.do(get("Mia", "/repositories")).has(t, http.StatusOK, `hx-swap="morph:innerHTML"`)
	for _, path := range []string{"/static/idiomorph-ext.min.js", "/static/morph.js"} {
		a.do(get("", path)).has(t, http.StatusOK)
	}
}
