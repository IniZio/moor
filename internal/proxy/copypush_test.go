package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// gitBackend serves the bare repositories under root over git http-backend, pushes allowed, and counts each request
// with the Authorization header it came with.
type gitBackend struct {
	mu    sync.Mutex
	seen  []string
	auths []string
	cgi   *cgi.Handler
}

func newGitBackend(t *testing.T, root string) *gitBackend {
	t.Helper()
	return &gitBackend{cgi: &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(runGit(t, ".", "--exec-path")), "git-http-backend"), InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}}
}

func (b *gitBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.seen = append(b.seen, r.Method+" "+r.URL.Path)
	b.auths = append(b.auths, r.Header.Get("Authorization"))
	b.mu.Unlock()
	toEnd(b.cgi).ServeHTTP(w, r)
}

// toEnd serves h with the request's length dropped, so a test that ends a push early leaves no git http-backend
// spinning.
func toEnd(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.ContentLength, r.TransferEncoding = -1, nil
		h.ServeHTTP(w, r)
	})
}

func (b *gitBackend) requests() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.seen...)
}

// uploadAuths is the Authorization header of each request after the first from that asks for git-upload-pack.
func (b *gitBackend) uploadAuths(from int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for i := from; i < len(b.seen); i++ {
		if strings.Contains(b.seen[i], "git-upload-pack") {
			out = append(out, b.auths[i])
		}
	}
	return out
}

// copyPushRig is a task on shop-web whose push rule on oursky/os-agent allows the cases on main, with GitHub's
// os-agent served over TLS and, when the task is measured, a copy of os-agent whose main holds a commit GitHub lacks.
type copyPushRig struct {
	g        *rig
	github   *gitBackend
	copies   *gitBackend
	ghBare   string
	copyBare string
}

const osAgentURL = "https://github.com/oursky/os-agent.git"

func newCopyPushRig(t *testing.T, measured bool) *copyPushRig {
	t.Helper()
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	f := newHomeForge(t)
	ghRoot, copyRoot := t.TempDir(), t.TempDir()
	c := &copyPushRig{ghBare: filepath.Join(ghRoot, "oursky/os-agent.git"), copyBare: filepath.Join(copyRoot, "github.com/oursky/os-agent.git")}
	for _, bare := range []string{c.ghBare, c.copyBare} {
		runGit(t, ".", "clone", "-q", "--bare", f.url("oursky/os-agent"), bare)
		runGit(t, bare, "config", "http.receivepack", "true")
	}
	work := filepath.Join(t.TempDir(), "w")
	runGit(t, ".", "clone", "-q", c.copyBare, work)
	writeFile(t, work, "repos/hkfc/project-map/cases.feature", "Feature: sign in\n  Scenario: from the first push\n")
	commitAll(t, work, "the Try's first push")
	runGit(t, work, "push", "-q", "origin", "main")

	c.github, c.copies = newGitBackend(t, ghRoot), newGitBackend(t, copyRoot)
	up := httptest.NewTLSServer(c.github)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	open := func(context.Context, domain.Copy, func(context.Context) (string, error), proxy.CopyStore) (proxy.Shadow, int64, error) {
		return c.copies, 0, nil
	}
	c.g = newRig(t, wire.Policy{}, func(cfg *proxy.Config) {
		cfg.Upstream = &tls.Config{RootCAs: roots, ServerName: "example.com"}
		cfg.Shadow = open
	})
	proxy.ForgeAt(c.g.p, hostPort(up))
	pol := readPolicy(1, "github.com", "oursky/os-agent")
	pol.DefaultBranch = "main"
	pol.Pushes = []wire.PushTarget{{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "main"}}
	pol.DefaultPush = []wire.DefaultPush{{Host: "github.com", Path: "oursky/os-agent", Rules: mapsOnMain()}}
	if measured {
		pol.Copies = []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "oursky/os-agent"}, Commit: c.main(t, c.copyBare)}}
	}
	c.g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return c.g.p.Refresh(context.Background()) == nil })
	return c
}

func (c *copyPushRig) main(t *testing.T, bare string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, bare, "rev-parse", "main"))
}

// clone is a work tree of os-agent, cloned through the proxy.
func (c *copyPushRig) clone(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "os-agent")
	runGit(t, ".", "-c", "http.proxy="+c.g.proxy, "clone", "-q", osAgentURL, dir)
	return dir
}

// push pushes main of dir to os-agent through the proxy and gives git's output and whether it passed.
func (c *copyPushRig) push(t *testing.T, dir string) (string, bool) {
	t.Helper()
	cmd := exec.Command("git", "-c", "http.proxy="+c.g.proxy, "push", osAgentURL, "main")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// A measured task's push that the rule allows passes when only its copy holds the old commit, lands in the copy, and
// GitHub gets no request for it.
func TestAMeasuredRuledPushReadsTheOldCommitFromItsCopy(t *testing.T) {
	c := newCopyPushRig(t, true)
	ghMain := c.main(t, c.ghBare)
	dir := c.clone(t)
	writeFile(t, dir, "repos/pilot/project-map/new.feature", "Feature: checkout\n")
	commitAll(t, dir, "the Try's second push")
	if out, ok := c.push(t, dir); !ok {
		t.Fatalf("a push the rule allows was refused: %s", out)
	}
	if got, want := c.main(t, c.copyBare), headOf(t, dir); got != want {
		t.Errorf("main in the copy is %s, want the pushed %s", got, want)
	}
	if got := c.main(t, c.ghBare); got != ghMain {
		t.Errorf("main on GitHub moved to %s", got)
	}
	if got := c.github.requests(); len(got) != 0 {
		t.Errorf("GitHub got %q, want no request", got)
	}
	if got := c.copies.uploadAuths(0); len(got) == 0 || slices.ContainsFunc(got, func(a string) bool { return a != "" }) {
		t.Errorf("the fetches that went to the copy carried Authorization %q, want some, all empty", got)
	}
}

// The same push with a path outside the rule gets the refusal a real run gets, and the copy keeps its main.
func TestAMeasuredRuledPushOutsideTheRuleGetsTheRealRunsRefusal(t *testing.T) {
	run := readmeRefusal(t, false)
	if !strings.Contains(run, "push rule") || !strings.Contains(run, casesGlob) {
		t.Fatalf("the real run's refusal %q does not name the rule", run)
	}
	if got := readmeRefusal(t, true); got != run {
		t.Errorf("the measured task got\n%s\nwant the real run's\n%s", got, run)
	}
}

// readmeRefusal pushes a change of README.md to os-agent's main, which the rule does not allow, and gives the line of
// git's output that names README.md. The main the push goes to, GitHub's or the copy's, must not move.
func readmeRefusal(t *testing.T, measured bool) string {
	t.Helper()
	c := newCopyPushRig(t, measured)
	bare := c.ghBare
	if measured {
		bare = c.copyBare
	}
	before := c.main(t, bare)
	dir := c.clone(t)
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "readme")
	out, ok := c.push(t, dir)
	if ok {
		t.Fatalf("measured %v: a push changing README.md passed: %s", measured, out)
	}
	if got := c.main(t, bare); got != before {
		t.Errorf("measured %v: main moved to %s", measured, got)
	}
	i := slices.IndexFunc(strings.Split(out, "\n"), func(line string) bool { return strings.Contains(line, "README.md") })
	if i < 0 {
		t.Fatalf("measured %v: the refusal does not name README.md: %s", measured, out)
	}
	return strings.Split(out, "\n")[i]
}

// A task no Try measures reads the old commit of a ruled push from GitHub.
func TestAnUnmeasuredRuledPushReadsTheOldCommitFromGitHub(t *testing.T) {
	c := newCopyPushRig(t, false)
	dir := c.clone(t)
	writeFile(t, dir, "repos/pilot/project-map/new.feature", "Feature: checkout\n")
	commitAll(t, dir, "add cases")
	before := len(c.github.requests())
	if out, ok := c.push(t, dir); !ok {
		t.Fatalf("a push the rule allows was refused: %s", out)
	}
	if got, want := c.main(t, c.ghBare), headOf(t, dir); got != want {
		t.Errorf("main on GitHub is %s, want the pushed %s", got, want)
	}
	if got := c.github.requests()[before:]; !strings.Contains(strings.Join(got, "\n"), "POST /oursky/os-agent.git/git-upload-pack") {
		t.Errorf("GitHub got %q for the push, want the guard's fetch", got)
	}
	if got := c.copies.requests(); len(got) != 0 {
		t.Errorf("a copy got %q, want none", got)
	}
	// The fetch reaches GitHub with the credential the rule gives, here the token the portal mints for os-agent alone,
	// which a private repository needs.
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:read-oursky/os-agent"))
	got := c.github.uploadAuths(before)
	if len(got) == 0 {
		t.Fatal("GitHub got no upload-pack request for the push")
	}
	for _, a := range got {
		if a != want {
			t.Errorf("the guard's fetch carried Authorization %q, want the rule's credential %q", a, want)
		}
	}
}
