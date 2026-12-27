package shadowforge_test

import (
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// api is the real API as the shadow sees it: it knows acme/shop, whose newest issue is 41, and records every call.
type api struct {
	mu    sync.Mutex
	calls []string
	// auths is the Authorization header of each call, in the order they came.
	auths []string
	// refusesIssues answers a read of the issues 403, as GitHub does for a token without issues: read.
	refusesIssues bool
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.calls = append(a.calls, r.Method+" "+r.URL.Path+" "+string(body))
	a.auths = append(a.auths, r.Header.Get("Authorization"))
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/repos/acme/shop/issues" && a.refusesIssues:
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Resource not accessible by integration"}`)
	case r.URL.Path == "/repos/acme/shop/issues":
		_, _ = io.WriteString(w, `[{"number":41}]`)
	case strings.Contains(string(body), "PullRequestByNumber") && strings.Contains(string(body), `"pr_number":7`):
		_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequest":{"id":"PR_7","url":"https://github.com/acme/shop/pull/7","number":7}}}}`)
	case strings.Contains(string(body), "PullRequestForBranch"):
		_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequests":{"nodes":[]},"defaultBranchRef":{"name":"main"}}}}`)
	case r.URL.Path == "/meta":
		_, _ = io.WriteString(w, `{"installed_version":"3.18.0"}`)
	case strings.Contains(string(body), "__type("):
		_, _ = io.WriteString(w, `{"data":{}}`)
	case strings.Contains(string(body), "query RepositoryInfo"):
		_, _ = io.WriteString(w, `{"data":{"repository":{"id":"R_1","name":"shop","owner":{"login":"acme"},"viewerPermission":"READ","defaultBranchRef":{"name":"main"}}}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	}
}

// seen is every call the real API has had, in order.
func (a *api) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...)
}

func (a *api) writes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, c := range a.calls {
		if !strings.HasPrefix(c, "GET ") && !strings.Contains(c, "query") {
			out = append(out, c)
		}
	}
	return out
}

// ghTry is a Try whose shadow has try/fix pushed, served as a GitHub Enterprise host so the real gh can reach it.
type ghTry struct {
	api       *api
	host, env []string
	dir       string
}

func newGHTry(t *testing.T) ghTry {
	t.Helper()
	return newGHTryOn(t, &api{})
}

// newGHTryOn is newGHTry over up as the real API.
func newGHTryOn(t *testing.T, up *api) ghTry {
	t.Helper()
	tr := newTry(t)
	dir, _ := work(t, tr, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")
	g, err := shadowforge.SeedGit(t.Context(), t.TempDir(), tr.shadow, token)
	if err != nil {
		t.Fatal(err)
	}
	forge := shadowforge.NewForge("acme/shop", g, "https://moor.example/tries/7", up)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.TrimPrefix(strings.Replace(r.URL.Path, "/api/graphql", "/graphql", 1), "/api/v3")
		forge.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	ca := filepath.Join(home, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	host := srv.Listener.Addr().String()
	return ghTry{api: up, host: []string{"-R", host + "/acme/shop"}, dir: home, env: append(os.Environ(),
		"SSL_CERT_FILE="+ca, "GH_CONFIG_DIR="+home, "GH_ENTERPRISE_TOKEN="+token, "GH_HOST="+host,
		"GH_PROMPT_DISABLED=1", "NO_COLOR=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_PAGER=cat")}
}

func (g ghTry) gh(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if args[0] == "pr" {
		args = append(args, g.host...)
	}
	cmd := exec.Command("gh", args...)
	cmd.Dir, cmd.Env = g.dir, g.env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (g ghTry) mustGH(t *testing.T, args ...string) string {
	t.Helper()
	out, err := g.gh(t, args...)
	if err != nil {
		t.Fatalf("gh %v: %v: %s\nthe real API saw %q", args, err, out, g.api.calls)
	}
	return out
}

func TestGHOpensReadsAndCommentsOnAShadowPullRequest(t *testing.T) {
	g := newGHTry(t)
	if out := g.mustGH(t, "pr", "create", "--head", "try/fix", "--base", "main", "--title", "Fix the shop", "--body", "Adds fix.txt"); !strings.HasSuffix(out, "https://moor.example/tries/7/pulls/42") {
		t.Errorf("gh pr create printed %q, want the Try page's pull request 42", out)
	}
	view := g.mustGH(t, "pr", "view", "42")
	for _, want := range []string{"title:\tFix the shop", "Adds fix.txt", "url:\thttps://moor.example/tries/7/pulls/42", "additions:\t1"} {
		if !strings.Contains(view, want) {
			t.Errorf("gh pr view lacks %q:\n%s", want, view)
		}
	}
	if diff := g.mustGH(t, "pr", "diff", "42"); !strings.Contains(diff, "+++ b/fix.txt") || !strings.Contains(diff, "+fix") {
		t.Errorf("gh pr diff gave:\n%s", diff)
	}
	g.mustGH(t, "pr", "comment", "42", "--body", "Looks right")
	var pr struct{ Comments []struct{ Body string } }
	if err := json.Unmarshal([]byte(g.mustGH(t, "pr", "view", "42", "--json", "comments")), &pr); err != nil || len(pr.Comments) != 1 || pr.Comments[0].Body != "Looks right" {
		t.Errorf("the comment did not come back: %v %+v", err, pr)
	}
	if w := g.api.writes(); len(w) != 0 {
		t.Errorf("writes reached the real API: %q", w)
	}
}

func TestAWriteTheShadowDoesNotKeepIsRefusedByName(t *testing.T) {
	g := newGHTry(t)
	out, err := g.gh(t, "pr", "comment", "7", "--body", "on a real pull request")
	if err == nil || !strings.Contains(out, "does not simulate") {
		t.Errorf("a comment on a real pull request went or said something else: %v: %s", err, out)
	}
	out, err = g.gh(t, "api", "-X", "POST", "repos/acme/shop/labels", "-f", "name=bug")
	if err == nil || !strings.Contains(out, "moor does not simulate POST /repos/acme/shop/labels") {
		t.Errorf("a label went or said something else: %v: %s", err, out)
	}
	if w := g.api.writes(); len(w) != 0 {
		t.Errorf("writes reached the real API: %q", w)
	}
}

// A Try whose read token cannot read the repository's issues still opens a pull request: the shadow numbers it after
// its own, from 1, instead of failing.
func TestGHOpensAShadowPullRequestWhenTheRealIssuesAreRefused(t *testing.T) {
	g := newGHTryOn(t, &api{refusesIssues: true})
	if out := g.mustGH(t, "pr", "create", "--head", "try/fix", "--base", "main", "--title", "Fix the shop", "--body", "Adds fix.txt"); !strings.HasSuffix(out, "https://moor.example/tries/7/pulls/1") {
		t.Errorf("gh pr create printed %q, want the Try page's pull request 1", out)
	}
	if view := g.mustGH(t, "pr", "view", "1"); !strings.Contains(view, "Fix the shop") {
		t.Errorf("gh pr view 1 gave:\n%s", view)
	}
	out, err := g.gh(t, "api", "-X", "POST", "repos/acme/shop/labels", "-f", "name=bug")
	if err == nil || !strings.Contains(out, "do not retry it or work around it") {
		t.Errorf("a label went or gave no Try advice: %v: %s", err, out)
	}
}
