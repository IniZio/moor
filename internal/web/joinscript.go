package web

import (
	"context"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strings"
	"text/template"

	"github.com/go-chi/chi/v5"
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

// joinText writes into the script only sums the release key signed: a sum fetched beside the tarball, or read unsigned
// from the release, would catch a broken download but not a replaced one.
func (s *server) joinText(ctx context.Context) string {
	values, ok := s.joinValues(ctx)
	if !ok {
		return noRunner
	}
	var b strings.Builder
	if err := joinScript.Execute(&b, values); err != nil {
		return noRunner
	}
	return b.String()
}

// joinValues is what the script is filled with, and false when this portal can serve no real one.
func (s *server) joinValues(ctx context.Context) (map[string]string, bool) {
	rel := s.deps.RunnerReleases
	if rel == nil || s.public == "" {
		return nil, false
	}
	values := map[string]string{"Portal": shellQuote(s.public)}
	for key, arch := range map[string]string{"AMD64": "amd64", "ARM64": "arm64"} {
		u, err := rel.Signed(ctx, "linux", arch)
		if sum, bad := hex.DecodeString(u.SHA256); err != nil || bad != nil || len(sum) != 32 || !versionName.MatchString(u.Build) {
			return nil, false
		}
		values[key], values[key+"Sum"] = shellQuote(u.URL), u.SHA256
		values["Downloading"] = shellQuote("Downloading moor-runner " + u.Build + ".")
	}
	return values, true
}

// joinLine is the line a person pastes on a host, or empty where this portal serves no real /join.sh at all. It does
// not wait on the release: /join.sh itself says so when it cannot serve a script.
func (s *server) joinLine() string {
	if s.deps.RunnerReleases == nil || s.public == "" {
		return ""
	}
	return "curl -fsSL " + s.public + "/join.sh | sh"
}

// warmJoin reads the release once in the background, so the first /join.sh finds it held.
func (s *server) warmJoin() {
	if s.deps.RunnerReleases == nil || s.public == "" {
		return
	}
	go s.joinValues(context.Background())
}
