package web

import (
	"context"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strings"
	"text/template"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/runnerrelease"
)

//go:embed join.sh.tmpl
var joinTemplate string

var joinScript = template.Must(template.New("join.sh").Parse(joinTemplate))

const noRunner = "#!/bin/sh\necho 'This moor publishes no runner for its build, so it cannot add a host yet.' >&2\nexit 1\n"

// joinRoute serves the one line's script that adds a host, for a person on the host who is signed in nowhere there.
func (s *server) joinRoute(r chi.Router) {
	r.Get("/join.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write([]byte(s.joinText(r.Context())))
	})
}

// joinText writes into the script only sums the release key signed, as sh checks no signature: a sum fetched beside
// the tarball, or read unsigned from the release, would catch a broken download but not a replaced one.
func (s *server) joinText(ctx context.Context) string {
	rel := s.deps.RunnerReleases
	if rel == nil || s.deps.ReleaseKey == nil || s.public == "" {
		return noRunner
	}
	values := map[string]string{"Portal": shellQuote(s.public)}
	for key, arch := range map[string]string{"AMD64": "amd64", "ARM64": "arm64"} {
		u, err := rel.Release(ctx, "linux", arch)
		if err == nil {
			err = runnerrelease.Admit(s.deps.ReleaseKey, u, "linux", arch)
		}
		if sum, bad := hex.DecodeString(u.SHA256); err != nil || bad != nil || len(sum) != 32 || !versionName.MatchString(u.Build) {
			return noRunner
		}
		values[key], values[key+"Sum"] = shellQuote(u.URL), u.SHA256
		values["Downloading"] = shellQuote("Downloading moor-runner " + u.Build + ".")
	}
	var b strings.Builder
	if err := joinScript.Execute(&b, values); err != nil {
		return noRunner
	}
	return b.String()
}
