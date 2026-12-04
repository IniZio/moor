// Package shadowforge is the forge a Try writes to instead of GitHub. Git is its git half: one Try's copy of one
// repository, seeded from the forge with a read token and served over git's smart HTTP by git http-backend, so a
// push lands in the copy and a fetch sees the forge's branches plus the Try's own.
package shadowforge

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// bare is the repository's folder under the shadow's folder.
const bare = "shadow.git"

// services are the smart HTTP paths the shadow answers, the ends of a request's path.
var services = []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"}

// gitEnv keeps the user's and the system's git config away from every git the shadow runs.
var gitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}

// preReceive refuses what the proxy's push guard refuses, with its words: a tag, a delete, the default branch,
// and main or master when the forge named no default. The default branch is the copy's HEAD, as the forge gave it.
const preReceive = `#!/bin/sh
head=$(git symbolic-ref -q HEAD | tr '[:upper:]' '[:lower:]')
while read -r old new ref; do
	low=$(printf %s "$ref" | tr '[:upper:]' '[:lower:]')
	case "$ref" in refs/tags/*) echo "pushing tags is not allowed from a task" >&2; exit 1 ;; esac
	case "$new" in *[!0]*) ;; *) echo "deleting a branch is not allowed from a task" >&2; exit 1 ;; esac
	if [ -n "$head" ] && [ "$low" = "$head" ]; then
		echo "pushing to the default branch is not allowed from a task" >&2; exit 1
	fi
	if [ -z "$head" ]; then case "$low" in refs/heads/main|refs/heads/master)
		echo "pushing to the default branch is not allowed from a task: the default branch could not be read, so main and master are refused" >&2; exit 1 ;;
	esac; fi
done
`

// Git is one Try's shadow of one repository. It serves the smart HTTP paths at the end of any request path, so the
// proxy can hand it a request for github.com/owner/name.git as it came.
type Git struct {
	repo    string
	backend *cgi.Handler
	// seeded is each branch the forge had at the seed, at its commit.
	seeded map[string]string
}

// SeedGit copies the branches and tags of the repository at url into dir, reading it with token as GitHub's
// x-access-token, and gives the shadow that serves the copy. The token is kept nowhere.
func SeedGit(ctx context.Context, dir, url, token string) (*Git, error) {
	repo := filepath.Join(dir, bare)
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	if err := run(ctx, dir, append([]string{
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic,
	}, gitEnv...), "clone", "-q", "--bare", url, repo); err != nil {
		return nil, fmt.Errorf("seed the shadow of %s: %w", url, err)
	}
	if err := run(ctx, repo, gitEnv, "config", "http.receivepack", "true"); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(repo, "hooks", "pre-receive"), []byte(preReceive), 0o700); err != nil { //nolint:gosec // a hook must be executable
		return nil, fmt.Errorf("the shadow's push guard: %w", err)
	}
	libexec, err := exec.CommandContext(ctx, "git", "--exec-path").Output()
	if err != nil {
		return nil, fmt.Errorf("find git http-backend: %w", err)
	}
	g := &Git{repo: repo, backend: &cgi.Handler{
		Path:       filepath.Join(strings.TrimSpace(string(libexec)), "git-http-backend"),
		Env:        append([]string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"}, gitEnv...),
		InheritEnv: []string{"PATH"},
	}}
	g.seeded, err = g.heads(ctx)
	return g, err
}

// ServeHTTP answers a fetch, an ls-remote or a push from the copy. Any other path is not found.
func (g *Git) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, s := range services {
		if strings.HasSuffix(r.URL.Path, s) {
			r = r.Clone(r.Context())
			r.URL.Path = "/" + bare + s
			g.backend.ServeHTTP(w, r)
			return
		}
	}
	http.NotFound(w, r)
}

// out runs git on the copy and gives what it printed.
func (g *Git) out(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = g.repo, append([]string{"PATH=" + os.Getenv("PATH")}, gitEnv...)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

func run(ctx context.Context, dir string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = dir, append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}
