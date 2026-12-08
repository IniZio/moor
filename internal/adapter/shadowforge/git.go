// Package shadowforge is the forge a Try writes to instead of GitHub. Git is its git half: one Try's copy of one
// repository, seeded from the forge with a read token and served over git's smart HTTP by git http-backend, so a
// push lands in the copy and a fetch sees the forge's refs, its pull requests' too, plus the Try's own.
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
	"slices"
	"strconv"
	"strings"
)

// bare is the repository's folder under the shadow's folder.
const bare = "shadow.git"

// services are the smart HTTP paths the shadow answers, the ends of a request's path.
var services = []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"}

// gitEnv keeps the user's and the system's git config away from every git the shadow runs.
var gitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}

// seededFile holds, in the copy, the commit of each branch and pull request the forge had at the seed, one to a line.
const seededFile = "moor-seeded"

// MaxBundle is the most the objects the Try pushed past the forge's branches may take as a bundle: the proxy saves
// them to the portal after each push, so a push past it is refused.
const MaxBundle = 50 << 20

// preReceive refuses what the proxy's push guard refuses, with its words: a tag, a delete, the default branch,
// and main or master when the forge named no default. The default branch is the copy's HEAD, as the forge gave it.
// It refuses a write of the shadow's own refs/pull, and a push after which the objects the Try pushed past the
// forge's branches would pack to more than moor.maxbundle bytes.
const preReceive = `#!/bin/sh
head=$(git symbolic-ref -q HEAD | tr '[:upper:]' '[:lower:]')
news=
while read -r old new ref; do
	low=$(printf %s "$ref" | tr '[:upper:]' '[:lower:]')
	case "$ref" in refs/tags/*) echo "pushing tags is not allowed from a task" >&2; exit 1 ;; esac
	case "$ref" in refs/pull/*) echo "refs/pull is the forge's own, a push cannot write it" >&2; exit 1 ;; esac
	case "$new" in *[!0]*) ;; *) echo "deleting a branch is not allowed from a task" >&2; exit 1 ;; esac
	if [ -n "$head" ] && [ "$low" = "$head" ]; then
		echo "pushing to the default branch is not allowed from a task" >&2; exit 1
	fi
	if [ -z "$head" ]; then case "$low" in refs/heads/main|refs/heads/master)
		echo "pushing to the default branch is not allowed from a task: the default branch could not be read, so main and master are refused" >&2; exit 1 ;;
	esac; fi
	news="$news $new"
done
max=$(git config moor.maxbundle)
size=$({ git for-each-ref --format='%(objectname)' refs/heads refs/pull; printf '%s\n' $news; echo --not; cat moor-seeded; } | git pack-objects --revs --stdout -q | wc -c)
if [ "$size" -gt "$max" ]; then
	echo "a Try's shadow forge keeps at most $((max / 1048576)) MiB of pushed objects, and this push would make it $((size / 1048576)) MiB: push less" >&2; exit 1
fi
`

// Git is one Try's shadow of one repository. It serves the smart HTTP paths at the end of any request path, so the
// proxy can hand it a request for github.com/owner/name.git as it came.
type Git struct {
	repo    string
	backend *cgi.Handler
	// seeded is each branch and pull request ref the forge had at the seed, by its whole name, at its commit.
	seeded map[string]string
}

// SeedGit copies every ref of the repository at url into dir, refs/pull included, reading it with token as GitHub's
// x-access-token, and gives the shadow that serves the copy. The token is kept nowhere. A push past MaxBundle is refused.
func SeedGit(ctx context.Context, dir, url, token string) (*Git, error) {
	return seedGit(ctx, dir, url, token, MaxBundle)
}

func seedGit(ctx context.Context, dir, url, token string, maxBundle int64) (*Git, error) {
	repo := filepath.Join(dir, bare)
	env := slices.Clone(gitEnv)
	if token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	if err := run(ctx, dir, env, "clone", "-q", "--mirror", url, repo); err != nil {
		return nil, fmt.Errorf("seed the shadow of %s: %w", url, err)
	}
	if err := run(ctx, repo, gitEnv, "config", "http.receivepack", "true"); err != nil {
		return nil, err
	}
	if err := run(ctx, repo, gitEnv, "config", "moor.maxbundle", strconv.FormatInt(maxBundle, 10)); err != nil {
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
	if g.seeded, err = g.refs(ctx, "refs/heads", "refs/pull"); err != nil {
		return nil, err
	}
	var seeded strings.Builder
	for _, sha := range g.seeded {
		seeded.WriteString(sha + "\n")
	}
	if err := os.WriteFile(filepath.Join(repo, seededFile), []byte(seeded.String()), 0o600); err != nil {
		return nil, fmt.Errorf("the shadow's seeded branches: %w", err)
	}
	return g, nil
}

// madeRefs are the refs that hold what the Try made: each branch it pushed since the seed, and its pull requests.
func (g *Git) madeRefs(ctx context.Context) ([]string, error) {
	out, err := g.out(ctx, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/pull")
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		ref, sha, ok := strings.Cut(line, " ")
		if ok && g.seeded[ref] != sha {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

// Bundle is a git bundle of the objects the Try pushed that the forge's refs at the seed lack, under the refs
// that hold them, none when it pushed none.
func (g *Git) Bundle(ctx context.Context) ([]byte, error) {
	refs, err := g.madeRefs(ctx)
	if err != nil || len(refs) == 0 {
		return nil, err
	}
	not := []string{"--not"}
	for _, sha := range g.seeded {
		not = append(not, sha)
	}
	count, err := g.out(ctx, append(append([]string{"rev-list", "--count"}, refs...), not...)...)
	if err != nil || strings.TrimSpace(count) == "0" {
		return nil, err
	}
	b, err := g.out(ctx, append(append([]string{"bundle", "create", "-q", "-"}, refs...), not...)...)
	return []byte(b), err
}

// restore adds the objects of bundle to the copy and sets each of refs, a ref to its commit, as a copy recreated
// mid-Try picks up what the Try pushed before.
func (g *Git) restore(ctx context.Context, bundle []byte, refs map[string]string) error {
	if len(bundle) > 0 {
		f := filepath.Join(g.repo, "moor-restore.bundle")
		if err := os.WriteFile(f, bundle, 0o600); err != nil {
			return fmt.Errorf("restore the shadow: %w", err)
		}
		defer func() { _ = os.Remove(f) }()
		if _, err := g.out(ctx, "bundle", "unbundle", f); err != nil {
			return fmt.Errorf("restore the shadow from its bundle: %w", err)
		}
	}
	for ref, sha := range refs {
		if _, err := g.out(ctx, "update-ref", ref, sha); err != nil {
			return fmt.Errorf("restore %s of the shadow at %s: %w", ref, sha, err)
		}
	}
	return nil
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
