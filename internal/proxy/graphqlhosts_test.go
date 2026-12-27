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

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// graphQLHost stands in for every upstream: GitHub's API and a GraphQL service that is not GitHub's, such as
// Linear. It records the host and credential of each request it gets, and answers as GitHub does to createIssue.
type graphQLHost struct {
	mu   sync.Mutex
	seen []string
}

func (h *graphQLHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.seen = append(h.seen, r.Host+" "+r.Header.Get("Authorization"))
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"data":{"createIssue":{"issue":{"id":"I_1","url":"https://github.com/example-org/shop-web/issues/1"}}}}`))
}

func (h *graphQLHost) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.seen...)
}

const linearHost = "api.linear.app"

// linearRule passes POST /graphql to Linear with its key. listed gives it the graphql_mutations key with names.
func linearRule(listed bool, names ...string) wire.PolicyRule {
	r := withCred(rule("linear", linearHost, "POST /graphql"), "linear", wire.Inject{Header: "Authorization", Form: "{secret}"})
	r.GraphQLListed, r.GraphQLMutations = listed, names
	return r
}

// githubRule passes POST /graphql to GitHub's API, listed or not.
func githubRule(listed bool, names ...string) wire.PolicyRule {
	r := withCred(rule("github", "api.github.com", "POST /graphql"), "github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	r.GraphQLListed, r.GraphQLMutations = listed, names
	return r
}

type graphQLRig struct {
	*forgeRig
	up *graphQLHost
}

func newGraphQLRig(t *testing.T, rules ...wire.PolicyRule) *graphQLRig {
	t.Helper()
	h := &graphQLHost{}
	up := httptest.NewTLSServer(h)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) { c.Upstream = &tls.Config{RootCAs: roots, ServerName: "example.com"} })
	proxy.ForgeAt(g.p, hostPort(up))
	g.portal.set(policy(1, rules...))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	return &graphQLRig{forgeRig: &forgeRig{rig: g}, up: h}
}

func gqlBody(t *testing.T, query string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// passes sends query to host and fails unless it reaches the upstream with the rule's credential.
func (g *graphQLRig) passes(t *testing.T, host, query string) {
	t.Helper()
	before := len(g.up.requests())
	code, got, _ := g.sendPath(t, http.MethodPost, host, "/graphql", gqlBody(t, query))
	seen := g.up.requests()
	if code != http.StatusOK || len(seen) != before+1 || !strings.HasPrefix(seen[len(seen)-1], host+" ") || !strings.Contains(seen[len(seen)-1], value) {
		t.Errorf("%s %s: %d %q, upstream saw %v", host, query, code, got, seen[before:])
	}
}

// refused sends query to host and fails unless the proxy refuses it with the reason and detail, and the upstream
// sees no request.
func (g *graphQLRig) refused(t *testing.T, host, query, reason, detail string) {
	t.Helper()
	before := len(g.up.requests())
	code, got, _ := g.sendPath(t, http.MethodPost, host, "/graphql", gqlBody(t, query))
	if code != http.StatusForbidden || !strings.HasPrefix(got, reason+" ") || !strings.Contains(got, detail) {
		t.Errorf("%s %s: %d %q, want %s with %q", host, query, code, got, reason, detail)
	}
	if seen := g.up.requests(); len(seen) != before {
		t.Errorf("%s %s: refused, yet the upstream saw %v", host, query, seen[before:])
	}
}

const (
	linearQuery   = `query { issues(first: 1) { nodes { id } } }`
	issueCreate   = `mutation { issueCreate(input: {title: "Flaky test"}) { success } }`
	commentCreate = `mutation { commentCreate(input: {body: "Done"}) { success } }`
	notListed     = "graphql_not_allowed"
)

func TestAListedRuleWithNoNamesPassesQueriesToAnotherHostAndRefusesEveryMutation(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(true))
	g.passes(t, linearHost, linearQuery)
	g.passes(t, linearHost, `query { viewer { id } organization { id } }`)
	g.refused(t, linearHost, issueCreate, notListed, "mutation issueCreate is not on the rule's graphql_mutations list")
}

func TestAListedRuleOnAnotherHostPassesOnlyTheMutationsItNames(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(true, "issueCreate", "mergeIssues"))
	g.passes(t, linearHost, issueCreate)
	g.passes(t, linearHost, `mutation { made: issueCreate(input: {title: "x"}) { success } }`)
	g.passes(t, linearHost, `mutation { mergeIssues(input: {}) { success } }`)
	g.refused(t, linearHost, commentCreate, notListed, "mutation commentCreate is not on the rule's graphql_mutations list")
	g.refused(t, linearHost, `mutation { issueCreate: commentCreate(input: {}) { success } }`, notListed, "mutation commentCreate is not on")
	g.refused(t, linearHost, `mutation { ...M } fragment M on Mutation { commentCreate(input: {}) { success } }`, notListed, "mutation commentCreate is not on")
	g.refused(t, linearHost, `subscription { issueCreated { id } }`, notListed, "a subscription is not allowed")
	before := len(g.up.requests())
	code, got, _ := g.sendPath(t, http.MethodPost, linearHost, "/graphql", []byte(`[{"query":"query { viewer { id } }"}]`))
	if code != http.StatusForbidden || !strings.Contains(got, "a batch of GraphQL requests is not allowed") || len(g.up.requests()) != before {
		t.Errorf("a batch: %d %q", code, got)
	}
}

func TestAMutationToAnotherHostReportsNoForgeOutput(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(true, "createIssue"))
	g.passes(t, linearHost, `mutation { createIssue(input: {title: "x"}) { issue { id url } } }`)
	time.Sleep(100 * time.Millisecond)
	if got := g.portal.outputReports(); len(got) != 0 {
		t.Fatalf("outputs %+v", got)
	}
}

func TestARuleWithoutTheKeyLetsAnotherHostsGraphQLThroughUnread(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(false))
	g.passes(t, linearHost, commentCreate)
	g.passes(t, linearHost, `subscription { issueCreated { id } }`)
}

func TestGitHubsAPIIsReadAsBeforeUnderAnyRule(t *testing.T) {
	for name, gh := range map[string]wire.PolicyRule{
		"no key": githubRule(false),
		"listed": githubRule(true, "createPullRequest", "mergePullRequest", "createRef"),
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraphQLRig(t, gh, linearRule(true))
			g.refused(t, "api.github.com", `query { organization(login: "other-org") { id } }`, notListed, "query organization is not allowed")
			g.refused(t, "api.github.com", `mutation { mergePullRequest(input: {}) { clientMutationId } }`, "merge_not_allowed", "mergePullRequest")
			g.refused(t, "api.github.com", `mutation { createRef(input: {}) { clientMutationId } }`, "push_not_allowed", "createRef")
			if gh.GraphQLListed {
				g.passes(t, "api.github.com", `query { viewer { login } }`)
				g.refused(t, "api.github.com", commentCreate, notListed, "mutation commentCreate is not on")
			} else {
				g.refused(t, "api.github.com", `mutation { createPullRequest(input: {}) { clientMutationId } }`, notListed, "mutation createPullRequest is not on")
			}
		})
	}
}

// sendPath sends method to path on host as JSON and gives the code, the reason and body, and the requests the
// upstream saw for it.
func (g *graphQLRig) sendPath(t *testing.T, method, host, path string, body []byte) (int, string, []string) {
	t.Helper()
	return g.sendWith(t, method, host, path, header("Content-Type", "application/json"), body)
}

// sendWith is sendPath with the request's headers given, each value its own header line.
func (g *graphQLRig) sendWith(t *testing.T, method, host, path string, h http.Header, body []byte) (int, string, []string) {
	t.Helper()
	before := len(g.up.requests())
	req, err := http.NewRequest(method, "https://"+host+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = h
	resp, err := g.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("X-Deny-Reason") + " " + string(b), g.up.requests()[before:]
}

// header builds headers from name and value pairs, adding each pair as its own line.
func header(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(pairs); i += 2 {
		h.Add(pairs[i], pairs[i+1])
	}
	return h
}

const onlyGraphQL = "a rule that has graphql_mutations lets through only a POST of JSON to /graphql"

// refusedPath fails unless the request is refused as one a listed rule does not let through, unseen upstream.
func (g *graphQLRig) refusedPath(t *testing.T, method, host, path string, body []byte) {
	t.Helper()
	code, got, seen := g.sendPath(t, method, host, path, body)
	if code != http.StatusForbidden || !strings.HasPrefix(got, notListed+" ") || !strings.Contains(got, onlyGraphQL) || len(seen) != 0 {
		t.Errorf("%s %s: %d %q, upstream saw %v", method, path, code, got, seen)
	}
}

// passedPath fails unless the request reaches the upstream with the rule's credential.
func (g *graphQLRig) passedPath(t *testing.T, method, host, path string, body []byte) {
	t.Helper()
	code, got, seen := g.sendPath(t, method, host, path, body)
	if code != http.StatusOK || len(seen) != 1 || !strings.HasPrefix(seen[0], host+" ") || !strings.Contains(seen[0], value) {
		t.Errorf("%s %s: %d %q, upstream saw %v", method, path, code, got, seen)
	}
}

// openLinearRule passes every request to Linear with its key. listed gives it the graphql_mutations key with names.
func openLinearRule(listed bool, names ...string) wire.PolicyRule {
	r := linearRule(listed, names...)
	r.Allow = []string{"*"}
	return r
}

func TestAListedRuleRefusesThePathInAnotherCase(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(true))
	for _, path := range []string{"/GRAPHQL", "/GraphQL"} {
		g.refusedPath(t, http.MethodPost, linearHost, path, gqlBody(t, issueCreate))
		g.refusedPath(t, http.MethodPost, linearHost, path, gqlBody(t, linearQuery))
	}
}

func TestAListedRuleOpenToEveryRequestLetsThroughOnlyAPostToGraphQL(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true))
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/graphql/x"},
		{http.MethodPost, "/%67raphql"},
		{http.MethodPost, "/api/graphql"},
		{http.MethodGet, "/graphql"},
		{http.MethodGet, "/issues"},
		{http.MethodPost, "/rest"},
		{http.MethodPost, "/graphql?query=%7Bviewer%7Bid%7D%7D"},
		{http.MethodPost, "/graphql?x=1"},
	} {
		g.refusedPath(t, c.method, linearHost, c.path, gqlBody(t, linearQuery))
	}
	g.passedPath(t, http.MethodPost, linearHost, "/graphql", gqlBody(t, linearQuery))
	g.passedPath(t, http.MethodPost, linearHost, "/graphql/", gqlBody(t, linearQuery))
	g.refused(t, linearHost, issueCreate, notListed, "mutation issueCreate is not on the rule's graphql_mutations list")
}

func TestAListedRuleOpenToEveryRequestPassesTheMutationItNames(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true, "issueCreate"))
	g.passedPath(t, http.MethodPost, linearHost, "/graphql", gqlBody(t, issueCreate))
	g.refusedPath(t, http.MethodPost, linearHost, "/GraphQL", gqlBody(t, issueCreate))
}

func TestARuleWithoutTheKeyPassesAnyPathUnread(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(false))
	g.passedPath(t, http.MethodPost, linearHost, "/GRAPHQL", gqlBody(t, issueCreate))
	g = newGraphQLRig(t, githubRule(false), openLinearRule(false))
	g.passedPath(t, http.MethodPost, linearHost, "/graphql/x", gqlBody(t, issueCreate))
	g.passedPath(t, http.MethodPost, linearHost, "/graphql?x=1", gqlBody(t, issueCreate))
}

func TestAGitHubRuleWithTheKeyStillPassesItsRESTRequests(t *testing.T) {
	gh := githubRule(true)
	gh.Allow = []string{"POST /graphql", "GET /repos/{repo}/issues"}
	g := newGraphQLRig(t, gh, linearRule(true))
	g.passedPath(t, http.MethodGet, "api.github.com", "/repos/example-org/shop-web/issues", nil)
	g.passedPath(t, http.MethodGet, "api.github.com", "/repos/example-org/shop-web/issues?state=open", nil)
}

// formSmuggle is one JSON query to a reader of JSON, and an issueDelete mutation to a reader of form bodies.
const formSmuggle = `{"query":"{viewer{id}}","variables":{"x":"&query=mutation%7BissueDelete(id:%22abc%22)%7Bsuccess%7D%7D&z="}}`

// refusedWith fails unless a POST to /graphql with these headers is refused as one a listed rule does not let
// through, unseen upstream.
func (g *graphQLRig) refusedWith(t *testing.T, host string, h http.Header, body []byte) {
	t.Helper()
	code, got, seen := g.sendWith(t, http.MethodPost, host, "/graphql", h, body)
	if code != http.StatusForbidden || !strings.HasPrefix(got, notListed+" ") || !strings.Contains(got, onlyGraphQL) || len(seen) != 0 {
		t.Errorf("%v: %d %q, upstream saw %v", h, code, got, seen)
	}
}

// passedWith fails unless a request with these headers reaches the upstream with the rule's credential.
func (g *graphQLRig) passedWith(t *testing.T, method, host, path string, h http.Header, body []byte) {
	t.Helper()
	code, got, seen := g.sendWith(t, method, host, path, h, body)
	if code != http.StatusOK || len(seen) != 1 || !strings.HasPrefix(seen[0], host+" ") || !strings.Contains(seen[0], value) {
		t.Errorf("%s %s %v: %d %q, upstream saw %v", method, path, h, code, got, seen)
	}
}

func TestAListedRuleRefusesABodyThatIsNotJSON(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true))
	g.refusedWith(t, linearHost, header("Content-Type", "application/x-www-form-urlencoded"), []byte(formSmuggle))
	for _, ct := range []string{"application/graphql", "text/plain", "multipart/form-data; boundary=x"} {
		g.refusedWith(t, linearHost, header("Content-Type", ct), gqlBody(t, linearQuery))
	}
	g.refusedWith(t, linearHost, header(), gqlBody(t, linearQuery))
}

func TestAListedRuleRefusesTwoContentTypes(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true))
	g.refusedWith(t, linearHost, header("Content-Type", "application/json", "Content-Type", "application/x-www-form-urlencoded"), []byte(formSmuggle))
	g.refusedWith(t, linearHost, header("Content-Type", "application/x-www-form-urlencoded", "Content-Type", "application/json"), []byte(formSmuggle))
}

func TestAListedRuleRefusesAnotherCharsetAnEncodingOrAnUpgrade(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true))
	for _, h := range []http.Header{
		header("Content-Type", "application/json; charset=utf-16"),
		header("Content-Type", "application/json", "Content-Encoding", "gzip"),
		header("Content-Type", "application/json", "Content-Encoding", "identity"),
		header("Content-Type", "application/json", "Upgrade", "websocket", "Connection", "Upgrade"),
	} {
		g.refusedWith(t, linearHost, h, gqlBody(t, linearQuery))
	}
}

func TestAListedRulePassesJSONInAnyCaseAndUTF8(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(true))
	for _, ct := range []string{"application/json", "Application/JSON", "application/json; charset=UTF-8"} {
		g.passedWith(t, http.MethodPost, linearHost, "/graphql", header("Content-Type", ct), gqlBody(t, linearQuery))
	}
}

func TestARuleWithoutTheKeyPassesAFormBodyUnread(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), openLinearRule(false))
	g.passedWith(t, http.MethodPost, linearHost, "/graphql", header("Content-Type", "application/x-www-form-urlencoded"), []byte(formSmuggle))
}

func TestGitHubsAPIKeepsItsOwnGraphQLHandling(t *testing.T) {
	for name, listed := range map[string]bool{"no key": false, "listed": true} {
		t.Run(name, func(t *testing.T) {
			gh := githubRule(listed)
			gh.Allow = []string{"*"}
			g := newGraphQLRig(t, gh, linearRule(true))
			viewer := gqlBody(t, `query { viewer { login } }`)
			g.passedWith(t, http.MethodPost, "api.github.com", "/graphql?x=1", header("Content-Type", "application/json"), viewer)
			g.passedWith(t, http.MethodPost, "api.github.com", "/graphql", header("Content-Type", "text/plain"), viewer)
			g.passedWith(t, http.MethodPost, "api.github.com", "/graphql", header("Content-Type", "application/x-www-form-urlencoded"), viewer)
			code, got, seen := g.sendWith(t, http.MethodGet, "api.github.com", "/graphql", header(), nil)
			if code != http.StatusForbidden || !strings.HasPrefix(got, notListed+" ") || !strings.Contains(got, "a GraphQL request is a POST with a body") || len(seen) != 0 {
				t.Errorf("GET /graphql: %d %q, upstream saw %v", code, got, seen)
			}
		})
	}
}
