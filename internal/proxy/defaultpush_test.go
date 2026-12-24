package proxy_test

import (
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// casesGlob is the grant's paths for os-agent: each project's test cases.
const casesGlob = "repos/*/project-map/**"

// homeForge serves oursky/os-agent and example-org/docs-site over git http-backend, each with main holding a README and
// one project's cases, and pushes allowed, as GitHub takes them.
type homeForge struct {
	root, host string
}

func newHomeForge(t *testing.T) homeForge {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	runGit(t, src, "init", "-q", "-b", "main")
	writeFile(t, src, "README.md", "home\n")
	writeFile(t, src, "repos/hkfc/project-map/cases.feature", "Feature: sign in\n")
	runGit(t, src, "add", ".")
	runGit(t, src, "commit", "-q", "-m", "home")
	for _, repo := range []string{"oursky/os-agent", "example-org/docs-site"} {
		bare := filepath.Join(root, repo+".git")
		runGit(t, ".", "clone", "-q", "--bare", src, bare)
		runGit(t, bare, "config", "http.receivepack", "true")
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(runGit(t, ".", "--exec-path")), "git-http-backend"), InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(toEnd(backend))
	t.Cleanup(srv.Close)
	return homeForge{root: root, host: localhost(srv)}
}

func (f homeForge) url(repo string) string { return "http://" + f.host + "/" + repo + ".git" }

// main is the commit main of repo points at on the forge.
func (f homeForge) main(t *testing.T, repo string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, filepath.Join(f.root, repo+".git"), "rev-parse", "main"))
}

// clone is a work tree of repo, cloned past the proxy.
func (f homeForge) clone(t *testing.T, repo string) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, ".", "clone", "-q", f.url(repo), dir)
	runGit(t, dir, "config", "user.email", "task@example.org")
	runGit(t, dir, "config", "user.name", "task")
	return dir
}

// defaultPushRig is a task on shop-web granted push on os-agent and docs-site, both with default branch main, and the
// default-branch grant paths on os-agent, none when paths is nil.
func defaultPushRig(t *testing.T, paths []string) (*rig, homeForge) {
	t.Helper()
	f := newHomeForge(t)
	g, _ := pushGrantedRig(t, func(p *wire.Policy) {
		*p = readPolicy(1, f.host, "oursky/os-agent", "example-org/docs-site")
		p.DefaultBranch = "main"
		p.Pushes = []wire.PushTarget{
			{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "main"},
			{Host: "github.com", Path: "example-org/docs-site", DefaultBranch: "main"},
		}
		if paths != nil {
			p.DefaultPush = []wire.DefaultPush{{Host: "github.com", Path: "oursky/os-agent", Paths: paths}}
		}
	})
	return g, f
}

// gitPush runs git push in dir past the proxy and gives its output and whether it passed.
func (g *rig) gitPush(t *testing.T, dir string, args ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "http.proxy=" + g.proxy, "push"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func TestAGrantedFastForwardOfTheDefaultBranchWithinItsPathsPasses(t *testing.T) {
	g, f := defaultPushRig(t, []string{casesGlob})
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: sign in\n  Scenario: wrong password\n")
	writeFile(t, dir, "repos/pilot/project-map/new.feature", "Feature: checkout\n")
	commitAll(t, dir, "add cases")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main"); !ok {
		t.Fatalf("a granted push to main was refused: %s", out)
	}
	if got, want := f.main(t, "oursky/os-agent"), headOf(t, dir); got != want {
		t.Fatalf("main on the forge is %s, want the pushed %s", got, want)
	}
}

func TestAGrantedPushTouchingAPathOutsideItsGlobsIsRefusedNamingThePath(t *testing.T) {
	g, f := defaultPushRig(t, []string{casesGlob})
	before := f.main(t, "oursky/os-agent")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "cases and readme")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main")
	if ok {
		t.Fatalf("a push changing README.md passed: %s", out)
	}
	for _, want := range []string{"README.md", "push_default", casesGlob} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not name %q: %s", want, out)
		}
	}
	if got := f.main(t, "oursky/os-agent"); got != before {
		t.Fatalf("main moved to %s", got)
	}
}

func TestAGrantedForcePushToTheDefaultBranchIsRefused(t *testing.T) {
	g, f := defaultPushRig(t, []string{casesGlob})
	before := f.main(t, "oursky/os-agent")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: rewritten\n")
	runGit(t, dir, "commit", "-q", "-a", "--amend", "-m", "rewritten home")
	out, ok := g.gitPush(t, dir, "--force", f.url("oursky/os-agent"), "main")
	if ok || !strings.Contains(out, "fast-forward") {
		t.Fatalf("a force push to main was not refused as no fast-forward: %s", out)
	}
	if got := f.main(t, "oursky/os-agent"); got != before {
		t.Fatalf("main moved to %s", got)
	}
}

func TestADefaultBranchPushWithoutTheGrantIsRefused(t *testing.T) {
	g, f := defaultPushRig(t, nil)
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	commitAll(t, dir, "cases")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main")
	if ok || !strings.Contains(out, refusedDefault) {
		t.Fatalf("a push to main without the grant was not refused: %s", out)
	}
}

func TestTheGrantDoesNotOpenAnotherRepositorysDefaultBranch(t *testing.T) {
	g, f := defaultPushRig(t, []string{casesGlob})
	dir := f.clone(t, "example-org/docs-site")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	commitAll(t, dir, "cases")
	out, ok := g.gitPush(t, dir, f.url("example-org/docs-site"), "main")
	if ok || !strings.Contains(out, refusedDefault) {
		t.Fatalf("a push to docs-site main was not refused: %s", out)
	}
}

func TestTheGrantDoesNotAllowDeletingTheDefaultBranch(t *testing.T) {
	g, f := defaultPushRig(t, []string{casesGlob})
	dir := f.clone(t, "oursky/os-agent")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), ":main")
	if ok || !strings.Contains(out, refusedDelete) {
		t.Fatalf("a delete of main was not refused: %s", out)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.org", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.org")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", msg)
}

func headOf(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
}
