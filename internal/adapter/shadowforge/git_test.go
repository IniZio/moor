package shadowforge_test

import (
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

const token = "read-token"

// try is one Try's shadow of acme/shop, whose forge has main, feature and pull request 7, served the way the proxy will route to it.
type try struct {
	forge, shadow       string // clone URLs
	main, feature, pull string // the forge's heads
}

func newTry(t *testing.T) try {
	t.Helper()
	up := forge(t)
	g, err := shadowforge.SeedGit(t.Context(), t.TempDir(), up, token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return try{forge: up, shadow: srv.URL + "/acme/shop.git", main: head(t, up, "refs/heads/main"), feature: head(t, up, "refs/heads/feature"), pull: head(t, up, pullHead)}
}

// pullHead is the forge's pull request 7, from a fork: its commit is on no branch.
const pullHead = "refs/pull/7/head"

// forge serves acme/shop, with main, feature and pull request 7, over git http-backend behind the token, as GitHub does. githometest
// answers go-git only: a real git client stops at the flush it sends before its NAK.
func forge(t *testing.T) string {
	t.Helper()
	return forgeBehind(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, password, _ := r.BasicAuth(); password != token {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				http.Error(w, "no credential", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
}

// forgeBehind is forge with gate in front of git http-backend, and weight more commits on main, each adding a file of
// 100 KB that does not compress. It takes filters, as GitHub does.
func forgeBehind(t *testing.T, weight int, gate func(http.Handler) http.Handler) string {
	t.Helper()
	url, _ := forgeRepo(t, weight, gate)
	return url
}

// forgeRepo is forgeBehind, with the forge's bare repository, which a test may write to as GitHub moving on.
func forgeRepo(t *testing.T, weight int, gate func(http.Handler) http.Handler) (url, bare string) {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	mustGit(t, src, "init", "-q", "-b", "main")
	mustGit(t, src, "commit", "-q", "--allow-empty", "-m", "shop")
	for i := range weight {
		commitFile(t, src, "heavy-"+strconv.Itoa(i)+".bin", randomBytes(t, 100<<10))
	}
	mustGit(t, src, "switch", "-q", "-c", "feature")
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("f"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, src, "add", "f.txt")
	mustGit(t, src, "commit", "-q", "-m", "feature")
	mustGit(t, src, "switch", "-q", "main")
	bare = filepath.Join(root, "acme", "shop.git")
	mustGit(t, ".", "clone", "-q", "--bare", src, bare)
	mustGit(t, src, "switch", "-q", "--detach")
	mustGit(t, src, "commit", "-q", "--allow-empty", "-m", "from a fork")
	mustGit(t, src, "push", "-q", bare, "HEAD:"+pullHead)
	mustGit(t, bare, "config", "uploadpack.allowFilter", "true")
	backend := &cgi.Handler{
		Path: filepath.Join(mustGit(t, ".", "--exec-path"), "git-http-backend"), InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(gate(backend))
	t.Cleanup(srv.Close)
	return srv.URL + "/acme/shop.git", bare
}

// git runs the git client in dir with no user or system config, as the forge's token where it asks for one.
func git(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=agent", "GIT_AUTHOR_EMAIL=agent@example.test",
		"GIT_COMMITTER_NAME=agent", "GIT_COMMITTER_EMAIL=agent@example.test",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.helper",
		"GIT_CONFIG_VALUE_0=!f() { echo username=x-access-token; echo password="+token+"; }; f")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return out
}

// head is the commit ref names at url, empty when it has none.
func head(t *testing.T, url, ref string) string {
	t.Helper()
	out := mustGit(t, t.TempDir(), "ls-remote", url, ref)
	hash, _, _ := strings.Cut(out, "\t")
	return hash
}

// work is a clone of the shadow with one new commit on branch.
func work(t *testing.T, tr try, branch string) (dir, commit string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "shop")
	mustGit(t, ".", "clone", "-q", tr.shadow, dir)
	mustGit(t, dir, "switch", "-q", "-c", branch)
	if err := os.WriteFile(filepath.Join(dir, "fix.txt"), []byte("fix"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "fix.txt")
	mustGit(t, dir, "commit", "-q", "-m", "fix")
	return dir, mustGit(t, dir, "rev-parse", "HEAD")
}

func TestAPushedBranchComesBackFromTheShadowAndNeverReachesTheForge(t *testing.T) {
	tr := newTry(t)
	dir, commit := work(t, tr, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")

	if got := head(t, tr.shadow, "refs/heads/try/fix"); got != commit {
		t.Errorf("ls-remote of the pushed branch gave %q, want %s", got, commit)
	}
	back := filepath.Join(t.TempDir(), "back")
	mustGit(t, ".", "clone", "-q", "--branch", "try/fix", tr.shadow, back)
	if got := mustGit(t, back, "rev-parse", "HEAD"); got != commit {
		t.Errorf("a clone of the pushed branch is at %s, want %s", got, commit)
	}
	if got := head(t, tr.forge, "refs/heads/try/fix"); got != "" {
		t.Errorf("the forge has the Try's branch at %s", got)
	}
}

func TestTheShadowServesTheForgesOwnBranchesUnchanged(t *testing.T) {
	tr := newTry(t)
	for ref, want := range map[string]string{"refs/heads/main": tr.main, "refs/heads/feature": tr.feature} {
		if got := head(t, tr.shadow, ref); got != want {
			t.Errorf("the shadow has %s at %q, want the forge's %s", ref, got, want)
		}
	}
	dir := filepath.Join(t.TempDir(), "f")
	mustGit(t, ".", "clone", "-q", "--branch", "feature", tr.shadow, dir)
	if got := mustGit(t, dir, "cat-file", "-p", "HEAD:f.txt"); got != "f" {
		t.Errorf("feature's f.txt reads %q", got)
	}
}

func TestTheShadowServesTheForgesPullRequestHeads(t *testing.T) {
	tr := newTry(t)
	if got := head(t, tr.shadow, pullHead); got != tr.pull {
		t.Errorf("the shadow has %s at %q, want the forge's %s", pullHead, got, tr.pull)
	}
	dir := t.TempDir()
	mustGit(t, dir, "init", "-q")
	mustGit(t, dir, "fetch", "-q", tr.shadow, pullHead)
	if got := mustGit(t, dir, "rev-parse", "FETCH_HEAD"); got != tr.pull {
		t.Errorf("a fetch of %s from the shadow gave %s, want %s", pullHead, got, tr.pull)
	}
}

func TestTheShadowRefusesWhatTheProxyRefuses(t *testing.T) {
	for _, c := range []struct{ name, refspec, why string }{
		{"default branch", "HEAD:main", "pushing to the default branch is not allowed from a task"},
		{"delete", ":feature", "deleting a branch is not allowed from a task"},
		{"tag", "HEAD:refs/tags/v1", "pushing tags is not allowed from a task"},
	} {
		t.Run(c.name, func(t *testing.T) { refusedPush(t, c.refspec, c.why) })
	}
}

// refusedPush pushes refspec from a clone of a new Try's shadow, which must fail with why and move no ref.
func refusedPush(t *testing.T, refspec, why string) {
	t.Helper()
	tr := newTry(t)
	dir, _ := work(t, tr, "try/fix")
	out, err := git(t, dir, "push", "origin", refspec)
	if err == nil || !strings.Contains(out, why) {
		t.Errorf("the push went or said something else: %v: %s", err, out)
	}
	for ref, want := range map[string]string{"refs/heads/main": tr.main, "refs/heads/feature": tr.feature, "refs/tags/v1": ""} {
		if got := head(t, tr.shadow, ref); got != want {
			t.Errorf("%s is at %q, want %q", ref, got, want)
		}
	}
}

func TestSeedingReadsTheForgeWithTheToken(t *testing.T) {
	if _, err := shadowforge.SeedGit(t.Context(), t.TempDir(), forge(t), "wrong"); err == nil {
		t.Error("a shadow seeded with a token the forge refuses")
	}
}

// authorizations is what a forge saw in the Authorization header of every request it served.
type authorizations struct {
	mu   sync.Mutex
	seen []string
}

func (a *authorizations) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.seen = append(a.seen, r.Header.Get("Authorization"))
		a.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (a *authorizations) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.seen)
}

func TestSeedingAPublicRepositoryWithNoTokenSendsNoAuthorization(t *testing.T) {
	var got authorizations
	up := forgeBehind(t, 0, got.gate)
	if _, err := shadowforge.SeedGit(t.Context(), t.TempDir(), up, ""); err != nil {
		t.Fatal(err)
	}
	seen := got.all()
	if len(seen) == 0 {
		t.Fatal("the forge saw no request")
	}
	for _, a := range seen {
		if a != "" {
			t.Errorf("the clone sent Authorization %q with no token, want none", a)
		}
	}
}

func TestSeedingWithATokenSendsItAsGitHubsBasicLogin(t *testing.T) {
	var got authorizations
	up := forgeBehind(t, 0, got.gate)
	if _, err := shadowforge.SeedGit(t.Context(), t.TempDir(), up, token); err != nil {
		t.Fatal(err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	seen := got.all()
	if len(seen) == 0 {
		t.Fatal("the forge saw no request")
	}
	for _, a := range seen {
		if a != want {
			t.Errorf("the clone sent Authorization %q, want %q", a, want)
		}
	}
}
