package main

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// shopGit serves example-org/shop-web, with main, over git http-backend behind a Basic password, as GitHub serves
// git. It gives the server's address and the repository's folder.
func shopGit(t *testing.T) (string, string) {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	runGit(t, src, "init", "-q", "-b", "main")
	runGit(t, src, "commit", "-q", "--allow-empty", "-m", "shop")
	bare := filepath.Join(root, "example-org", "shop-web.git")
	runGit(t, ".", "clone", "-q", "--bare", src, bare)
	backend := &cgi.Handler{
		Path: filepath.Join(runGit(t, ".", "--exec-path"), "git-http-backend"), InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, password, ok := r.BasicAuth(); !ok || password == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "no credential", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, bare
}

// runGit runs the git client in dir with no user or system config.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=agent", "GIT_AUTHOR_EMAIL=agent@example.test", "GIT_COMMITTER_NAME=agent", "GIT_COMMITTER_EMAIL=agent@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A Try's candidate arm pushes a branch and opens a pull request through its proxy's shadow route: both land in the
// arm's shadow, the real forge sees neither, the arm reads its pull request back, the other arm does not see it, and
// the Try page lists it with a link to a page of its body and diff.
func TestATrysPushAndPullRequestLandInItsShadowAndTheTryPageListsThem(t *testing.T) {
	gitURL, bare := shopGit(t)
	t.Setenv("TMPDIR", t.TempDir())
	r := newTryRigWith(t, "", func(c *config) { c.shadowGit = gitURL })
	cand, err := r.git.Commit("shadow-try", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"shadow-try"}`}).has(t, http.StatusCreated)
	byArm := armsOf(&hookRig{app: r.app, fake: r.gh, portal: r.portal}, r.ids(), domain.Commit(cand))
	id, other := string(byArm["cand"].ID), string(byArm["base"].ID)
	tk := newTokens(r.app.key)
	tok := tk.mint(domain.TaskID(id), domain.BoxProxy)
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)

	bearer := "http.extraHeader=Authorization: Bearer " + tok
	dir := filepath.Join(t.TempDir(), "shop")
	runGit(t, ".", "-c", bearer, "clone", "-q", srv.URL+"/internal/shadow/"+id+"/github.com/example-org/shop-web.git", dir)
	runGit(t, dir, "switch", "-q", "-c", "deps/lodash")
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"lodash":"4.17.21"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "package.json")
	runGit(t, dir, "commit", "-q", "-m", "Bump lodash to 4.17.21")
	runGit(t, dir, "-c", bearer, "push", "-q", "origin", "deps/lodash")

	pulls := "/internal/shadow/" + id + "/api.github.com/repos/example-org/shop-web/pulls"
	r.app.do(asProxy(http.MethodPost, pulls, tok, `{"title":"Bump lodash","head":"deps/lodash","base":"main","body":"Fixes CVE-2021-23337."}`)).
		has(t, http.StatusCreated, `"html_url":"https://portal.example.test/tasks/`+id+`/shadow/pulls/91"`)
	r.app.do(asProxy(http.MethodGet, pulls+"/91", tok, "")).has(t, http.StatusOK, `"title":"Bump lodash"`, `"body":"Fixes CVE-2021-23337."`)
	r.app.do(asProxy(http.MethodPost, "/internal/shadow/"+id+"/api.github.com/repos/example-org/shop-web/labels", tok, `{"name":"bug"}`)).
		has(t, http.StatusForbidden, "does not simulate")

	if n := len(r.gh.Opened()); n != 0 {
		t.Errorf("the real forge opened %d pull requests", n)
	}
	if got := runGit(t, ".", "--git-dir", bare, "branch", "--list", "deps/*"); got != "" {
		t.Errorf("the real forge has the Try's branch: %q", got)
	}
	r.app.do(asProxy(http.MethodGet, "/internal/shadow/"+other+"/api.github.com/repos/example-org/shop-web/pulls/91", tk.mint(domain.TaskID(other), domain.BoxProxy), "")).
		lacks(t, "Bump lodash")
	r.app.do(asProxy(http.MethodGet, pulls+"/91", tk.mint(domain.TaskID(id), domain.DeskProxy), "")).has(t, http.StatusUnauthorized)

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "deps/lodash", "Bump lodash to 4.17.21", "Bump lodash", "Fixes CVE-2021-23337.", `href="/tasks/`+id+`/shadow/pulls/91"`)
	mia.call(get("", "/tasks/"+id+"/shadow/pulls/91")).has(t, http.StatusOK, "Bump lodash", "Fixes CVE-2021-23337.", "+++ b/package.json", "deps/lodash")
	mia.call(get("", "/tasks/"+other+"/shadow/pulls/91")).has(t, http.StatusNotFound)
}

// A task no Try measures has no shadow: its proxy's token opens none.
func TestARunHasNoShadow(t *testing.T) {
	r := newHookRig(t, defaultHome())
	r.seed(fromSpec(seeded("41", 1, domain.Running, "Mia"), "pr-evidence"))
	tok := newTokens(r.key).mint("41", domain.BoxProxy)
	r.do(asProxy(http.MethodGet, "/internal/shadow/41/api.github.com/repos/example-org/shop-web/pulls/90", tok, "")).has(t, http.StatusUnauthorized)
}
