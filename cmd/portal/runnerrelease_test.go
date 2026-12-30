package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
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
	add.has(t, http.StatusCreated, "Run this on the machine.", srv.URL+"/download/v1.0.0-nightly.9")
	add.lacks(t, "moor host add")
	if get, join := strings.Index(add.body, "/download/v1.0.0-nightly.9"), strings.Index(add.body, `id="joincmd"`); get < 0 || join < get {
		t.Errorf("the download line is at %d and the join command at %d, want the download first", get, join)
	}
}

func TestAPortalWithNoRunnerReleaseSaysItPublishesNone(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	a.do(get("Mia", "/api/runner/release?os=linux&arch=amd64")).has(t, http.StatusNotFound, "This moor publishes no runner release.")
	add := a.do(hx(req{method: http.MethodPost, path: "/api/machines", person: "Mia"}))
	add.has(t, http.StatusCreated, "Run this on the machine.", "make runner-dist")
	add.lacks(t, "moor host add")
}
