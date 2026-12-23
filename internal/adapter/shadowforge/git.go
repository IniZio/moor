// Package shadowforge is the forge a Try writes to instead of GitHub. Git is its git half: one Try's copy of one
// repository, seeded from the forge with a read token and served over git's smart HTTP by git http-backend, so a
// push lands in the copy and a fetch sees the forge's refs, its pull requests' too, plus the Try's own.
package shadowforge

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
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

// gitEnv keeps the user's and the system's git config away from every git the shadow runs, and lets each, upload-pack
// too, fetch a file the blobless copy lacks from the forge.
var gitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=0"}

// copyConfig is the copy's own config: it takes pushes, and serves a blobless fetch and a fetch of one file, as GitHub does.
// A lazy fetch runs no maintenance, which would repack the copy under a fetch it serves.
var copyConfig = [][2]string{
	{"http.receivepack", "true"},
	{"uploadpack.allowFilter", "true"},
	{"uploadpack.allowAnySHA1InWant", "true"},
	{"maintenance.auto", "false"},
	{"gc.auto", "0"},
	{"fetch.writeCommitGraph", "false"},
}

// seededFile holds, in the copy, the commit of each ref of the arm's seed, one to a line.
const seededFile = "moor-seeded"

// MaxBundle is the most the objects the Try pushed past the forge's branches may take as a bundle: the proxy saves
// them to the portal after each push, so a push past it is refused.
const MaxBundle = 50 << 20

// preReceive refuses what the proxy's push guard refuses, with its words: a tag, a delete, the default branch,
// and main or master when the forge named no default. The default branch is the copy's HEAD, as the forge gave it.
// It refuses a write of the shadow's own refs/pull, and a push after which the objects the Try pushed past the
// forge's branches would pack to more than moor.maxbundle bytes. When MOOR_REFUSE is set it refuses every push with
// its value, so git answers a push the copy could not save in its own words.
const preReceive = `#!/bin/sh
if [ -n "$MOOR_REFUSE" ]; then echo "$MOOR_REFUSE" >&2; exit 1; fi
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
	// token reads the forge for a file the copy lacks, asked for each git the shadow runs.
	token func(context.Context) (string, error)
	// seeded is each ref of the arm's picture of the repository, by its whole name, at its commit: branches, tags
	// and pull request refs. The bundle and the size limit measure against it.
	seeded map[string]string
	// wrote is each branch the arm wrote, by its whole name, kept also when a push puts it back on its seeded commit.
	wrote map[string]bool
}

// SeedGit copies every ref of the repository at url into dir, refs/pull included, with no file: the copy fetches a
// file from the forge when a git asks for it. It reads the forge with token as GitHub's x-access-token, and gives the
// shadow that serves the copy. The token is kept on no disk. A push past MaxBundle is refused.
func SeedGit(ctx context.Context, dir, url, token string) (*Git, error) {
	return seedGit(ctx, dir, url, func(context.Context) (string, error) { return token, nil }, MaxBundle)
}

func seedGit(ctx context.Context, dir, url string, token func(context.Context) (string, error), maxBundle int64) (*Git, error) {
	repo := filepath.Join(dir, bare)
	g := &Git{repo: repo, token: token}
	env, err := g.env(ctx)
	if err != nil {
		return nil, err
	}
	if err := run(ctx, dir, env, "clone", "-q", "--mirror", "--filter=blob:none", url, repo); err != nil {
		return nil, fmt.Errorf("seed the shadow of %s: %w", url, err)
	}
	for _, kv := range append(copyConfig, [2]string{"moor.maxbundle", strconv.FormatInt(maxBundle, 10)}) {
		if err := run(ctx, repo, gitEnv, "config", kv[0], kv[1]); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "hooks", "pre-receive"), []byte(preReceive), 0o700); err != nil { //nolint:gosec // a hook must be executable
		return nil, fmt.Errorf("the shadow's push guard: %w", err)
	}
	libexec, err := exec.CommandContext(ctx, "git", "--exec-path").Output()
	if err != nil {
		return nil, fmt.Errorf("find git http-backend: %w", err)
	}
	g.backend = &cgi.Handler{
		Path:       filepath.Join(strings.TrimSpace(string(libexec)), "git-http-backend"),
		Env:        []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"},
		InheritEnv: []string{"PATH"},
	}
	seeded, err := g.refs(ctx)
	if err != nil {
		return nil, err
	}
	return g, g.setSeeded(seeded)
}

// setSeeded makes seeded the picture the copy measures what the arm made against.
func (g *Git) setSeeded(seeded map[string]string) error {
	var b strings.Builder
	for _, sha := range seeded {
		b.WriteString(sha + "\n")
	}
	if err := os.WriteFile(filepath.Join(g.repo, seededFile), []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("the shadow's seeded refs: %w", err)
	}
	g.seeded = seeded
	return nil
}

// start pins ref at commit, or the default branch when ref is empty, and pins nothing when commit is empty too.
func (g *Git) start(ctx context.Context, ref, commit string) error {
	if ref == "" && commit == "" {
		return nil
	}
	if ref == "" {
		var err error
		if ref, err = g.defaultRef(ctx); err != nil {
			return fmt.Errorf("pin the default branch of the shadow at %s: %w", commit, err)
		}
	}
	return g.pin(ctx, ref, commit)
}

// defaultRef is the ref the copy's HEAD names, the default branch as the forge gave it.
func (g *Git) defaultRef(ctx context.Context) (string, error) {
	out, err := g.out(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return "", fmt.Errorf("the copy has no default branch: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// pin sets ref to commit, fetching the commit from the forge when the copy lacks it, and takes it into the picture.
func (g *Git) pin(ctx context.Context, ref, commit string) error {
	if err := g.have(ctx, map[string]string{ref: commit}); err != nil {
		return err
	}
	if _, err := g.out(ctx, "update-ref", ref, commit); err != nil {
		return fmt.Errorf("pin %s of the shadow at %s: %w", ref, commit, err)
	}
	seeded := maps.Clone(g.seeded)
	seeded[ref] = commit
	return g.setSeeded(seeded)
}

// have fetches from the forge, by id, each commit of refs the copy lacks, as one that GitHub has moved past.
func (g *Git) have(ctx context.Context, refs map[string]string) error {
	lack, err := g.missing(ctx, slices.Collect(maps.Values(refs)))
	if err != nil || len(lack) == 0 {
		return err
	}
	env, err := g.env(ctx)
	if err == nil {
		err = g.fetch(ctx, env, lack)
	}
	if err != nil {
		for ref, sha := range refs {
			if slices.Contains(lack, sha) {
				return fmt.Errorf("GitHub no longer gives commit %s of %s: %w", sha, ref, err)
			}
		}
	}
	return err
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

// replace makes the copy the stored one: seeded is the arm's picture, the objects of bundle are what the arm pushed,
// and refs, a ref to its commit, are the copy's every ref, so any other goes. wrote are the branches the arm wrote.
func (g *Git) replace(ctx context.Context, bundle []byte, seeded, refs map[string]string, wrote map[string]bool) error {
	if err := g.have(ctx, seeded); err != nil {
		return err
	}
	if err := g.unbundle(ctx, bundle); err != nil {
		return err
	}
	if err := g.setRefs(ctx, refs); err != nil {
		return err
	}
	g.wrote = wrote
	return g.setSeeded(seeded)
}

// unbundle adds the objects of bundle to the copy.
func (g *Git) unbundle(ctx context.Context, bundle []byte) error {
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
	return nil
}

// setRefs sets the copy's every ref to refs, a ref to its commit, in one transaction, and deletes any other.
func (g *Git) setRefs(ctx context.Context, refs map[string]string) error {
	now, err := g.refs(ctx)
	if err != nil {
		return err
	}
	var cmds strings.Builder
	for ref := range now {
		if _, keep := refs[ref]; !keep {
			cmds.WriteString("delete " + ref + "\n")
		}
	}
	for ref, sha := range refs {
		cmds.WriteString("update " + ref + " " + sha + "\n")
	}
	cmd := exec.CommandContext(ctx, "git", "update-ref", "--stdin")
	cmd.Dir, cmd.Stdin = g.repo, strings.NewReader(cmds.String())
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, gitEnv...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set the shadow's refs to the stored copy: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// ServeHTTP answers a fetch, an ls-remote or a push from the copy. Any other path is not found.
func (g *Git) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(services, func(s string) bool { return strings.HasSuffix(r.URL.Path, s) })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	env, err := g.env(r.Context())
	if err == nil && services[i] == "/git-upload-pack" {
		r, err = g.prefetch(r, env)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	backend := *g.backend
	backend.Env = append(slices.Clone(backend.Env), env...)
	r = r.Clone(r.Context())
	r.URL.Path = "/" + bare + services[i]
	backend.ServeHTTP(w, r)
}

// env is gitEnv with a read token of the forge, for a git that may fetch a file the copy lacks.
func (g *Git) env(ctx context.Context) ([]string, error) {
	tok, err := g.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("a read token for the shadow: %w", err)
	}
	if tok == "" {
		return gitEnv, nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
	return append(slices.Clone(gitEnv), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic), nil
}

// out runs git on the copy and gives what it printed.
func (g *Git) out(ctx context.Context, args ...string) (string, error) {
	env, err := g.env(ctx)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = g.repo, append([]string{"PATH=" + os.Getenv("PATH")}, env...)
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
