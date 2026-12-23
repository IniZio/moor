package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"io/fs"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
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

// shopAPI is GitHub's API as the shadow reads it for gh: shop-web, whose newest issue is 90.
func shopAPI(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch q := string(body); {
	case r.URL.Path == "/repos/example-org/shop-web/issues":
		_, _ = io.WriteString(w, `[{"number":90}]`)
	case strings.Contains(q, "PullRequestForBranch"):
		_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequests":{"nodes":[]},"defaultBranchRef":{"name":"main"}}}}`)
	case strings.Contains(q, "RepositoryInfo"):
		_, _ = io.WriteString(w, `{"data":{"repository":{"id":"R_1","name":"shop-web","owner":{"login":"example-org"},"viewerPermission":"READ","defaultBranchRef":{"name":"main"}}}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	}
}

const shadowRules = "rules:\n" +
	"  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n" +
	"  github-api:\n    hosts: [api.github.com]\n    credential: github\n    inject: {header: Authorization, form: \"token {secret}\"}\n" +
	"    allow: [\"GET /repos/{repo}/**\", \"POST /repos/{repo}/**\", \"POST /graphql\"]\n    graphql_mutations: [createPullRequest]\n"

// A Try's candidate arm, through its Box egress proxy, pushes a branch with git and opens a pull request with gh: both
// land in the shadow forge its proxy seeded, the real forge sees neither, gh reads the pull request back, and the
// proxy saves what the arm made to the database. A proxy recreated mid-task, with a shadow seeded afresh, still
// serves the branch and the pull request and numbers the next one after it. A fresh portal on that database shows it
// on the Try page and the pull request's page.
func TestATrysPushAndPullRequestThroughItsProxyAreSavedAndAFreshPortalShowsThem(t *testing.T) {
	t.Parallel()
	gitURL, bare := shopGit(t)
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, shadowRules)
	// The Try pins shop-web at the head GitHub reports, which the git server must hold.
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: runGit(t, ".", "--git-dir", bare, "rev-parse", "main")})
	cand, err := r.git.Commit("shadow-try", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"shadow-try"}`}).has(t, http.StatusCreated)
	byArm := armsOf(&hookRig{app: r.app, fake: r.gh, portal: r.portal}, r.ids(), domain.Commit(cand))
	id := string(byArm["cand"].ID)
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	open := openCopies(t, gitURL, api.URL, id)
	env, stop := shadowProxy(t, srv.URL, r.app.key, id, open)

	dir := filepath.Join(t.TempDir(), "shop")
	agent(t, env, ".", "git", "clone", "-q", "https://github.com/example-org/shop-web.git", dir)
	agent(t, env, dir, "git", "switch", "-q", "-c", "deps/lodash")
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"lodash":"4.17.21"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	agent(t, env, dir, "git", "add", "package.json")
	agent(t, env, dir, "git", "commit", "-q", "-m", "Bump lodash to 4.17.21")
	agent(t, env, dir, "git", "push", "-q", "origin", "deps/lodash")
	repo := []string{"-R", "example-org/shop-web"}
	if out := agent(t, env, dir, "gh", append([]string{"pr", "create", "--head", "deps/lodash", "--base", "main", "--title", "Bump lodash", "--body", "Fixes CVE-2021-23337."}, repo...)...); !strings.HasSuffix(out, "/tasks/"+id+"/shadow/pulls/91") {
		t.Errorf("gh pr create printed %q, want the shadow's pull request 91", out)
	}
	if out := agent(t, env, dir, "gh", append([]string{"pr", "view", "91"}, repo...)...); !strings.Contains(out, "Bump lodash") || !strings.Contains(out, "Fixes CVE-2021-23337.") {
		t.Errorf("gh pr view 91 gave:\n%s", out)
	}

	wantRealForgeUntouched(t, len(r.gh.Opened()), bare)
	wantSavedShadow(t, r.cfg.database, id)

	stop()
	wantShadowKept(t, srv.URL, r.app.key, id, open, dir)

	r.restart()
	mia.call(get("", "/tries/1")).has(t, http.StatusOK, "deps/lodash", "Bump lodash to 4.17.21", "Fixes CVE-2021-23337.", `href="/tasks/`+id+`/shadow/pulls/91"`)
	mia.call(get("", "/tasks/"+id+"/shadow/pulls/91")).has(t, http.StatusOK, "Bump lodash", "Fixes CVE-2021-23337.", "+++ b/package.json", "deps/lodash")
	mia.call(get("", "/tasks/"+string(byArm["base"].ID)+"/shadow/pulls/91")).has(t, http.StatusNotFound)
}

// openCopies opens each copy as the proxy's command does, over the git and API servers at gitURL and apiURL, and gives
// the bytes of the files under its folder.
func openCopies(t *testing.T, gitURL, apiURL, id string) proxy.OpenShadow {
	t.Helper()
	return func(ctx context.Context, c domain.Copy, token func(context.Context) (string, error), store proxy.CopyStore) (proxy.Shadow, int64, error) {
		dir := t.TempDir()
		sh, err := shadowforge.Open(ctx, shadowforge.Seed{
			Dir: dir, Repo: string(c.Repo.Path), Git: gitURL, API: apiURL, Page: "https://portal.example.test/tasks/" + id + "/shadow",
			Token: token, Store: store, Ref: c.Ref, Commit: string(c.Commit), PullRequests: c.PullRequests,
		})
		if err != nil {
			return nil, 0, err //nolint:wrapcheck // the shadow names the repository
		}
		var n int64
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
			return nil
		})
		return sh, n, nil
	}
}

// wantRealForgeUntouched checks the real forge opened no pull request and its bare repository has no Try branch.
func wantRealForgeUntouched(t *testing.T, opened int, bare string) {
	t.Helper()
	if opened != 0 {
		t.Errorf("the real forge opened %d pull requests", opened)
	}
	if got := runGit(t, ".", "--git-dir", bare, "branch", "--list", "deps/*"); got != "" {
		t.Errorf("the real forge has the Try's branch: %q", got)
	}
}

// wantShadowKept starts the task's proxy again, as its container is recreated mid-task, and checks it serves the
// branch deps/lodash and pull request 91 the first proxy's shadow had, and numbers the next pull request 92.
func wantShadowKept(t *testing.T, portal string, key []byte, id string, open proxy.OpenShadow, dir string) {
	t.Helper()
	env, _ := shadowProxy(t, portal, key, id, open)
	repo := []string{"-R", "example-org/shop-web"}
	agent(t, env, dir, "git", "fetch", "-q", "origin", "deps/lodash")
	if got, want := runGit(t, dir, "rev-parse", "FETCH_HEAD"), runGit(t, dir, "rev-parse", "deps/lodash"); got != want {
		t.Errorf("a fetch of deps/lodash from the recreated proxy gave %s, want the pushed %s", got, want)
	}
	if out := agent(t, env, dir, "gh", append([]string{"pr", "view", "91"}, repo...)...); !strings.Contains(out, "Bump lodash") || !strings.Contains(out, "Fixes CVE-2021-23337.") {
		t.Errorf("gh pr view 91 through the recreated proxy gave:\n%s", out)
	}
	agent(t, env, dir, "git", "switch", "-q", "-c", "deps/react", "main")
	agent(t, env, dir, "git", "commit", "-q", "--allow-empty", "-m", "Bump react")
	agent(t, env, dir, "git", "push", "-q", "origin", "deps/react")
	if out := agent(t, env, dir, "gh", append([]string{"pr", "create", "--head", "deps/react", "--base", "main", "--title", "Bump react", "--body", "Keeps up."}, repo...)...); !strings.HasSuffix(out, "/tasks/"+id+"/shadow/pulls/92") {
		t.Errorf("gh pr create through the recreated proxy printed %q, want pull request 92", out)
	}
}

// restart closes the portal and serves its routes from a fresh one on the same database, as a deploy does.
func (r *tryRig) restart() {
	r.t.Helper()
	r.app.close()
	fresh, err := assemble(context.Background(), r.cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(fresh.close)
	r.app.handler = fresh.handler
}

// wantSavedShadow checks the copy the proxy saved of the task's repository for its arm run: the branch it pushed and
// pull request 91 with its diff.
func wantSavedShadow(t *testing.T, dsn, id string) {
	t.Helper()
	db, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	saved, _, err := db.LoadCopy(context.Background(), domain.TaskID(id), shopWeb, 0)
	made := saved.Made
	pull, _ := made.Pull(91)
	if err != nil || len(made.Branches) != 1 || made.Branches[0].Name != "deps/lodash" || pull.Body != "Fixes CVE-2021-23337." || !strings.Contains(pull.Diff, "+++ b/package.json") {
		t.Fatalf("the saved copy is %+v %v, want the branch and pull request 91 with its diff", made, err)
	}
}

// shadowProxy runs the task's Box egress proxy, with the shadow open seeds, against the portal at portal, and gives
// the environment that sends git and gh through it and a stop that ends it, as removing its container does.
func shadowProxy(t *testing.T, portal string, key []byte, id string, open proxy.OpenShadow) ([]string, func()) {
	t.Helper()
	ca, caPEM, err := proxy.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tok := newTokens(key).mint(domain.TaskID(id), domain.BoxProxy)
	trustNoUpstream := &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12}
	p := proxy.New(proxy.Config{Portal: portal, Task: id, Token: tok, Pass: "pw", Poll: 50 * time.Millisecond, CA: ca, Shadow: open, Upstream: trustNoUpstream})
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { p.Run(ctx); close(ran) }()
	srv := httptest.NewServer(p)
	stop := sync.OnceFunc(func() { cancel(); srv.Close(); <-ran })
	t.Cleanup(stop)
	select {
	case <-p.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the proxy read no policy")
	}
	home := t.TempDir()
	caFile := filepath.Join(home, "ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	via := strings.Replace(srv.URL, "http://", "http://x:pw@", 1)
	return append(os.Environ(), "HOME="+home, "HTTPS_PROXY="+via, "https_proxy="+via, "NO_PROXY=", "no_proxy=",
		"SSL_CERT_FILE="+caFile, "GIT_SSL_CAINFO="+caFile, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=agent", "GIT_AUTHOR_EMAIL=agent@example.test", "GIT_COMMITTER_NAME=agent", "GIT_COMMITTER_EMAIL=agent@example.test",
		"GH_TOKEN=moor-placeholder", "GH_CONFIG_DIR="+home, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_PAGER=cat", "NO_COLOR=1", "GH_HOST=github.com"), stop
}

// agent runs a command as the task's agent does, through its proxy.
func agent(t *testing.T, env []string, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The routes that saved and read a Try's shadow in one row per task are gone: the Box egress proxy of a task a Try
// measures gets the 404 of a route that is not there, for either method. Copies are kept on the copy routes only.
func TestTheOlderShadowRoutesAreNotThere(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seed(armOf("81", "81", false))
	tok := newTokens(a.key).mint("81", domain.BoxProxy)
	a.do(asProxy(http.MethodPost, "/internal/tasks/81/shadow", tok, `{"branches":[{"name":"deps/lodash"}],"pulls":[]}`)).has(t, http.StatusNotFound)
	a.do(asProxy(http.MethodGet, "/internal/tasks/81/shadow", tok, "")).has(t, http.StatusNotFound)
}
