package web

import (
	"context"
	"net/http"

	"github.com/IniZio/moor/internal/wire"
)

// RunnerReleases names this portal's runner release for a host's system and processor type, and where its tarball is.
type RunnerReleases interface {
	Release(ctx context.Context, os, arch string) (wire.Update, error)
	// Signed is the release only when the release key built into the portal signed its sum line, as join.sh, which
	// checks no signature, hands that sum to the host.
	Signed(ctx context.Context, os, arch string) (wire.Update, error)
	Asset(os, arch string) string
}

const msgNoRunnerRelease = "This moor publishes no runner release."

func (s *server) runnerRelease(w http.ResponseWriter, r *http.Request) {
	goos, arch := r.URL.Query().Get("os"), r.URL.Query().Get("arch")
	switch {
	case s.deps.RunnerReleases == nil:
		http.Error(w, msgNoRunnerRelease, http.StatusNotFound)
		return
	case goos == "" || arch == "":
		http.Error(w, "Name the host's system and processor type with os and arch.", http.StatusBadRequest)
		return
	}
	u, err := s.deps.RunnerReleases.Release(r.Context(), goos, arch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// runnerGet is the line that puts the runner of an x86_64 host in ~/.local/bin, empty when this portal publishes none.
func (s *server) runnerGet() string {
	if s.deps.RunnerReleases == nil {
		return ""
	}
	return "mkdir -p ~/.local/bin && curl -fsSL " + s.deps.RunnerReleases.Asset("linux", "amd64") + " | tar -xz -C ~/.local/bin"
}
