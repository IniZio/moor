package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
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
	code, got := g.sendTo(t, http.MethodPost, "https://"+host+"/graphql", gqlBody(t, query))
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
	code, got := g.sendTo(t, http.MethodPost, "https://"+host+"/graphql", gqlBody(t, query))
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
	code, got := g.sendTo(t, http.MethodPost, "https://"+linearHost+"/graphql", []byte(`[{"query":"query { viewer { id } }"}]`))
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
			g.refused(t, "api.github.com", `query { node(id: "R_1") { id } }`, notListed, "query node is not allowed")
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
