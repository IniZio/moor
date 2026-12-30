package web

import (
	_ "embed"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"text/template"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/wire"
)

//go:embed install.sh.tmpl
var installTemplate string

var installScript = template.Must(template.New("install.sh").Parse(installTemplate))

// noCommand is what a portal serves when no release holds a moor command for it: a script, so that curl piped to
// sh prints the reason, where a 404 would pipe nothing to sh and end without a word.
const noCommand = "#!/bin/sh\necho 'This moor publishes no command yet, so there is nothing to install from it.' >&2\nexit 1\n"

// versionName is a build that is safe inside the script's double quotes.
var versionName = regexp.MustCompile(`^[A-Za-z0-9._+~-]+$`)

// installRoute serves the script that puts the moor command on a laptop, for a person who has not signed in yet.
func (s *server) installRoute(r chi.Router) {
	r.Get("/install.sh", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write([]byte(s.installText()))
	})
}

// installText is the install script of this portal's build, or noCommand when it has no release address, a dev build,
// or no public address to tell the person to sign in at.
func (s *server) installText() string {
	values, ok := s.installValues()
	if !ok {
		return noCommand
	}
	var b strings.Builder
	if err := installScript.Execute(&b, values); err != nil {
		return noCommand
	}
	return b.String()
}

// installValues is what the script is filled with, and false where this portal can serve no real one. The Hosts and
// Boxes pages ask it too, so that they show the install line only where it works.
func (s *server) installValues() (map[string]string, bool) {
	build, release, portal := s.cfg.Build, releaseBase(s.cfg.ReleaseURL), s.public
	if build == "dev" || !versionName.MatchString(build) || release == "" || portal == "" {
		return nil, false
	}
	return map[string]string{
		"Build": build, "Base": shellQuote(release + "/v" + build), "Login": shellQuote("Next: moor login -portal " + portal),
		"Asset": wire.CLIAsset(build, "${os}", "${arch}"),
	}, true
}

// installLine is the line a person pastes on their own computer, or empty where this portal serves no real /install.sh.
func (s *server) installLine() string {
	if _, ok := s.installValues(); !ok {
		return ""
	}
	return "curl -fsSL " + s.public + "/install.sh | sh"
}

// releaseBase is the release address without a trailing slash, empty when it is not an http or https address.
func releaseBase(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return strings.TrimRight(address, "/")
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
