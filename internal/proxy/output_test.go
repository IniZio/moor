package proxy_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// forge answers as GitHub does at api.github.com: the GraphQL mutations gh sends and the REST writes, with the
// fields their real answers carry. A request the test marks failing gets GitHub's error shape.
type forge struct {
	mu   sync.Mutex
	fail bool
	seen int
	// auths is the Authorization header of each request the forge saw.
	auths []string
}

const prURL = "https://github.com/example-org/shop-web/pull/12"

func (f *forge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	fail := f.fail
	f.seen++
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/graphql" {
		if fail {
			_, _ = io.WriteString(w, `{"data":{"createPullRequest":null},"errors":[{"type":"UNPROCESSABLE","message":"A pull request already exists"}]}`)
			return
		}
		_, _ = io.WriteString(w, graphQLAnswer(string(body)))
		return
	}
	if fail {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"message":"Validation Failed"}`)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, restAnswers[r.Method+" "+r.URL.Path])
}

func graphQLAnswer(body string) string {
	switch {
	case strings.Contains(body, "createPullRequest"):
		return `{"data":{"createPullRequest":{"pullRequest":{"id":"PR_kw12","url":"` + prURL + `"}}}}`
	case strings.Contains(body, "markPullRequestReadyForReview"):
		return `{"data":{"markPullRequestReadyForReview":{"pullRequest":{"id":"PR_kw12"}}}}`
	case strings.Contains(body, "addComment"):
		return `{"data":{"addComment":{"commentEdge":{"node":{"url":"https://github.com/example-org/shop-web/pull/12#issuecomment-501"}}}}}`
	case strings.Contains(body, "createIssue"):
		return `{"data":{"createIssue":{"issue":{"id":"I_kw7","url":"https://github.com/example-org/shop-web/issues/7"}}}}`
	}
	return `{"data":{}}`
}

var restAnswers = map[string]string{
	"POST /repos/example-org/shop-web/pulls": `{"id":1,"node_id":"PR_kw13","number":13,"html_url":"https://github.com/example-org/shop-web/pull/13",` +
		`"title":"Bump lodash","draft":true,"url":"https://api.github.com/repos/example-org/shop-web/pulls/13"}`,
	"PATCH /repos/example-org/shop-web/pulls/13": `{"id":1,"node_id":"PR_kw13","number":13,"html_url":"https://github.com/example-org/shop-web/pull/13",` +
		`"title":"Bump lodash","draft":false}`,
	"PATCH /repos/example-org/shop-web/pulls/90": `{"id":2,"node_id":"PR_kw90","number":90,"html_url":"https://github.com/example-org/shop-web/pull/90",` +
		`"title":"Someone else's","draft":false}`,
	"POST /repos/example-org/shop-web/issues/13/comments": `{"id":502,"html_url":"https://github.com/example-org/shop-web/pull/13#issuecomment-502",` +
		`"body":"\n  The audit found two advisories.\nDetails below."}`,
	"POST /repos/example-org/shop-web/issues": `{"id":3,"node_id":"I_kw8","number":8,"html_url":"https://github.com/example-org/shop-web/issues/8","title":"Flaky checkout test"}`,
}

// ghGraphQL is a request body as gh sends it: its own query text, and the input as a variable.
func ghGraphQL(t *testing.T, query string, input map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query, "variables": map[string]any{"input": input}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// gh's own mutation texts, from cli/cli's api package.
const (
	ghCreatePR = `mutation PullRequestCreate($input: CreatePullRequestInput!) { createPullRequest(input: $input) { pullRequest { id url } } }`
	ghReady    = `mutation PullRequestReadyForReview($input:MarkPullRequestReadyForReviewInput!){markPullRequestReadyForReview(input: $input){pullRequest{id}}}`
	ghComment  = `mutation CommentCreate($input:AddCommentInput!){addComment(input: $input){commentEdge{node{url}}}}`
	ghIssue    = `mutation IssueCreate($input: CreateIssueInput!) { createIssue(input: $input) { issue { id url } } }`
)

type forgeRig struct {
	*rig
	forge *forge
}

// forgeRig runs the proxy with a rule for api.github.com that passes the task's writes, and a fake forge in its place.
func newForgeRig(t *testing.T, opts ...func(*proxy.Config)) *forgeRig {
	t.Helper()
	f := &forge{}
	up := httptest.NewTLSServer(f)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, append([]func(*proxy.Config){func(c *proxy.Config) { c.Upstream = &tls.Config{RootCAs: roots, ServerName: "example.com"} }}, opts...)...)
	proxy.ForgeAt(g.p, hostPort(up))
	gh := rule("github", "api.github.com", "POST /graphql", "POST /repos/{repo}/**", "PATCH /repos/{repo}/**")
	gh.GraphQLMutations = []string{"createPullRequest", "markPullRequestReadyForReview", "addComment", "createIssue"}
	g.portal.set(policy(1, gh))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	return &forgeRig{rig: g, forge: f}
}

func (g *forgeRig) send(t *testing.T, method, path string, body []byte) int {
	t.Helper()
	req, err := http.NewRequest(method, "https://api.github.com"+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func (f *fakePortal) outputReports() []wire.OutputReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wire.OutputReport(nil), f.outputs...)
}

func (g *forgeRig) settled(t *testing.T, want int) []wire.OutputReport {
	t.Helper()
	waitFor(t, "the output reports", func() bool { return len(g.portal.outputReports()) >= want })
	time.Sleep(100 * time.Millisecond)
	return g.portal.outputReports()
}

func TestEachForgeWriteTheForgeTakesIsReportedAsAnOutputWithItsLink(t *testing.T) {
	g := newForgeRig(t)
	writes := []struct {
		name, method, path string
		body               []byte
		want               wire.OutputReport
	}{
		{
			"gh pr create --draft", "POST", "/graphql", ghGraphQL(t, ghCreatePR, map[string]any{"repositoryId": "R_1", "title": "Fix checkout", "draft": true}),
			wire.OutputReport{Kind: "pull_request", URL: prURL, Title: "Fix checkout", Draft: true},
		},
		{
			"gh pr ready", "POST", "/graphql", ghGraphQL(t, ghReady, map[string]any{"pullRequestId": "PR_kw12"}),
			wire.OutputReport{Kind: "pull_request", URL: prURL, Title: "Fix checkout"},
		},
		{
			"gh pr comment", "POST", "/graphql", ghGraphQL(t, ghComment, map[string]any{"subjectId": "PR_kw12", "body": "Evidence attached.\nMore."}),
			wire.OutputReport{Kind: "comment", URL: prURL + "#issuecomment-501", Title: "Evidence attached."},
		},
		{
			"gh issue create", "POST", "/graphql", ghGraphQL(t, ghIssue, map[string]any{"repositoryId": "R_1", "title": "Checkout is slow"}),
			wire.OutputReport{Kind: "issue", URL: "https://github.com/example-org/shop-web/issues/7", Title: "Checkout is slow"},
		},
		{
			"REST pull request", "POST", "/repos/example-org/shop-web/pulls", []byte(`{"title":"Bump lodash","head":"deps","base":"main","draft":true}`),
			wire.OutputReport{Kind: "pull_request", URL: "https://github.com/example-org/shop-web/pull/13", Title: "Bump lodash", Draft: true},
		},
		{
			"REST ready", "PATCH", "/repos/example-org/shop-web/pulls/13", []byte(`{"draft":false}`),
			wire.OutputReport{Kind: "pull_request", URL: "https://github.com/example-org/shop-web/pull/13", Title: "Bump lodash"},
		},
		{
			"REST comment", "POST", "/repos/example-org/shop-web/issues/13/comments", []byte(`{"body":"The audit found two advisories."}`),
			wire.OutputReport{Kind: "comment", URL: "https://github.com/example-org/shop-web/pull/13#issuecomment-502", Title: "The audit found two advisories."},
		},
		{
			"REST issue", "POST", "/repos/example-org/shop-web/issues", []byte(`{"title":"Flaky checkout test"}`),
			wire.OutputReport{Kind: "issue", URL: "https://github.com/example-org/shop-web/issues/8", Title: "Flaky checkout test"},
		},
	}
	for i, w := range writes {
		if code := g.send(t, w.method, w.path, w.body); code/100 != 2 {
			t.Fatalf("%s: %d", w.name, code)
		}
		got := g.settled(t, i+1)
		if len(got) != i+1 || got[i] != w.want {
			t.Fatalf("%s: reports %+v, want last %+v", w.name, got, w.want)
		}
	}
}

func TestARefusedOrFailedWriteRecordsNothingAndSoDoesARefusedEditOfAnotherPullRequest(t *testing.T) {
	g := newForgeRig(t)
	if code := g.send(t, "POST", "/graphql", ghGraphQL(t, `mutation { mergePullRequest(input: {pullRequestId: "PR_1"}) { clientMutationId } }`, nil)); code != http.StatusForbidden {
		t.Fatalf("a merge: %d", code)
	}
	if code := g.send(t, "PATCH", "/repos/example-org/shop-web/pulls/90", []byte(`{"title":"x"}`)); code != http.StatusForbidden {
		t.Fatalf("an edit of a pull request the task did not make: %d", code)
	}
	g.forge.mu.Lock()
	g.forge.fail = true
	g.forge.mu.Unlock()
	g.send(t, "POST", "/graphql", ghGraphQL(t, ghCreatePR, map[string]any{"title": "Again"}))
	g.send(t, "POST", "/repos/example-org/shop-web/pulls", []byte(`{"title":"Again"}`))
	if got := g.settled(t, 0); len(got) != 0 {
		t.Fatalf("reports %+v", got)
	}
}

// reportServer answers each push with git's report-status in side-band 1, the statuses the test sets.
func reportServer(t *testing.T, status map[string]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		rs := packp.NewReportStatus()
		rs.UnpackStatus = "ok"
		for ref, s := range status {
			rs.CommandStatuses = append(rs.CommandStatuses, &packp.CommandStatus{ReferenceName: plumbing.ReferenceName(ref), Status: s})
		}
		w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		mux := sideband.NewMuxer(sideband.Sideband64k, w)
		_, _ = mux.WriteChannel(sideband.ProgressMessage, []byte("Resolving deltas: 100% (1/1)\n"))
		_ = rs.Encode(mux)
		_, _ = io.WriteString(w, "0000")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestABranchPushTheForgeTookIsReportedOnceForEachPush(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   int
	}{{"taken", "ok", 2}, {"rejected", "non-fast-forward", 0}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, host := pushTwice(t, c.status)
			got := g.settled(t, c.want)
			want := wire.OutputReport{Kind: "branch_push", URL: "http://" + host + "/example-org/shop-web/tree/deps/audit-1130", Title: "deps/audit-1130"}
			if len(got) != c.want || (c.want > 0 && (got[0] != want || got[1] != want)) {
				t.Fatalf("reports %+v", got)
			}
		})
	}
}

// pushTwice pushes one new branch twice to a git server that answers each ref with status.
func pushTwice(t *testing.T, status string) (*forgeRig, string) {
	t.Helper()
	up := reportServer(t, map[string]string{"refs/heads/deps/audit-1130": status})
	g := newRig(t, wire.Policy{})
	host := localhost(up)
	g.portal.set(policy(1, rule("git", host, "POST /**")))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	for range 2 {
		req, _ := http.NewRequest(http.MethodPost, "http://"+host+"/example-org/shop-web.git/git-receive-pack",
			bytes.NewReader(receivePack(t, gitCaps, create("refs/heads/deps/audit-1130"))))
		resp, err := g.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	return &forgeRig{rig: g}, host
}
