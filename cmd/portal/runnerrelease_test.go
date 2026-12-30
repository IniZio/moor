package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func withRelease(base string) func(*config) {
	return func(c *config) { c.runnerReleaseURL, c.build = base, "1.0.0-nightly.9" }
}

func TestASignedInPersonIsNamedTheRunnerReleaseOfASystemAndTheDialogSaysWhereItIs(t *testing.T) {
	t.Parallel()
	f := &releaseFiles{files: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.put(asset+".sha256", wire.SumLine(sum, "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"))
	a := newApp(t, withPublicURL, withRelease(srv.URL+"/download"))
	a.do(get("Mia", "/api/runner/release?os=linux&arch=arm64")).has(t, http.StatusOK, `"url":"`+srv.URL+asset+`"`, `"sha256":"`+sum+`"`)
	a.do(get("Mia", "/api/runner/release?os=linux")).has(t, http.StatusBadRequest)
	add := a.do(hx(req{method: http.MethodPost, path: "/api/machines", person: "Mia"}))
	add.has(t, http.StatusCreated, "moor host add user@host", srv.URL+"/download/v1.0.0-nightly.9")
}

func TestAPortalWithNoRunnerReleaseSaysItPublishesNone(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	a.do(get("Mia", "/api/runner/release?os=linux&arch=amd64")).has(t, http.StatusNotFound, "This moor publishes no runner release.")
	add := a.do(hx(req{method: http.MethodPost, path: "/api/machines", person: "Mia"}))
	add.has(t, http.StatusCreated, "moor host add user@host", "make runner-dist")
}
