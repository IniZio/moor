package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// recordedGh is one GraphQL body gh sent.
type recordedGh struct {
	Name string          `json:"name"`
	Body json.RawMessage `json:"body"`
}

// ghPrViewChecks are the bodies gh 2.102.0 sends for gh pr checks 12 and gh pr view 12 --json
// mergeable,mergeStateStatus,reviewDecision,comments, recorded against a local server, with the repository set to
// example-org/shop-web and the pull request's node id to PR_old.
func ghPrViewChecks(t *testing.T) []recordedGh {
	t.Helper()
	b, err := os.ReadFile("testdata/gh-2.102.0-pr-view-checks.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []recordedGh
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// githubAPIRule is the github-api rule of the initial settings, internal/settings/initial.go.
func githubAPIRule() wire.PolicyRule {
	r := withCred(rule("github-api", "api.github.com", "GET /repos/{repo}/**", "GET|POST /repos/{repo}/pulls", "POST /graphql"),
		"github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	r.GraphQLMutations = []string{
		"createPullRequest", "updatePullRequest", "markPullRequestReadyForReview", "convertPullRequestToDraft",
		"addComment", "updateIssueComment", "addPullRequestReview", "submitPullRequestReview", "requestReviews",
		"addLabelsToLabelable", "removeLabelsFromLabelable", "closePullRequest",
	}
	return r
}

// ghRig runs the proxy for a task on example-org/shop-web under the initial github-api rule, with GitHub answering from
// pullNodes. A Try's task reaches GitHub only through its shadow forge, which hands the queries to its own GitHub, so
// the GitHub a Try's proxy dials sees nothing. It gives the GitHub the task reaches and the one the proxy dials.
func ghRig(t *testing.T, try bool) (*forgeRig, *pullForge, *pullForge) {
	t.Helper()
	f, shadow := &pullForge{nodes: pullNodes}, &pullForge{nodes: pullNodes}
	up := httptest.NewTLSServer(f)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) {
		c.Upstream = &tls.Config{RootCAs: roots, ServerName: "example.com"}
		c.Shadow = func(context.Context, domain.Copy, func(context.Context) (string, error), proxy.CopyStore) (proxy.Shadow, int64, error) {
			return http.StripPrefix("/api.github.com", shadow), 0, nil
		}
	})
	proxy.ForgeAt(g.p, hostPort(up))
	pol := policy(1, githubAPIRule())
	if try {
		pol.ReadOnly, pol.Copies = true, []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, PullRequests: "write"}}
	}
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	if try {
		return &forgeRig{rig: g}, shadow, f
	}
	return &forgeRig{rig: g}, f, f
}

var runs = map[string]bool{"a real run": false, "a Try": true}

func TestGhPrViewAndChecksReadTheTasksPullRequest(t *testing.T) {
	for run, try := range runs {
		t.Run(run, func(t *testing.T) { wantGhReads(t, try) })
	}
}

// wantGhReads checks each recorded body passes unreported, and that a Try's lookups go to its shadow.
func wantGhReads(t *testing.T, try bool) {
	t.Helper()
	g, _, direct := ghRig(t, try)
	for _, c := range ghPrViewChecks(t) {
		if code, reason := g.call(t, "POST", "/graphql", c.Body); code != http.StatusOK {
			t.Errorf("%s: %d %s, want it passed", c.Name, code, reason)
		}
	}
	if lookups, _ := direct.seen(); try && len(lookups) != 0 {
		t.Errorf("a Try's proxy asked GitHub itself %d times, want every lookup sent to its shadow", len(lookups))
	}
	if r := g.portal.reports(); len(r) != 0 {
		t.Errorf("refusals reported: %+v", r)
	}
}

// ghChecksOf is gh pr checks' query of the pull request with node id.
func ghChecksOf(t *testing.T, id string) []byte {
	t.Helper()
	for _, c := range ghPrViewChecks(t) {
		if strings.Contains(c.Name, "node id") {
			return []byte(strings.Replace(string(c.Body), `"PR_old"`, `"`+id+`"`, 1))
		}
	}
	t.Fatal("no recorded checks query")
	return nil
}

func TestANodeQueryPastTheTasksRepositoriesStaysRefused(t *testing.T) {
	for run, try := range runs {
		t.Run(run, func(t *testing.T) {
			for _, c := range []struct {
				name   string
				body   func(t *testing.T) []byte
				reason domain.DenyReason
			}{
				{"a pull request on another repository", func(t *testing.T) []byte { return ghChecksOf(t, "PR_elsewhere") }, domain.DenyGraphQL},
				{"an issue of the task's repository", func(t *testing.T) []byte { return ghChecksOf(t, "I_issue") }, domain.DenyGraphQL},
				{"an id GitHub does not know", func(t *testing.T) []byte { return ghChecksOf(t, "R_secret") }, domain.DenyGraphQL},
				{"the task's pull request beside another's", func(t *testing.T) []byte {
					return gql(t, `{ a: node(id: "PR_old") { id } b: node(id: "PR_elsewhere") { id } }`, nil)
				}, domain.DenyGraphQL},
				{"an id the judge cannot read", func(t *testing.T) []byte { return gql(t, `query($id: ID!) { node(id: $id) { id } }`, nil) }, domain.DenyGraphQL},
				{"nodes by ids", func(t *testing.T) []byte { return gql(t, `{ nodes(ids: ["PR_old"]) { id } }`, nil) }, domain.DenyGraphQL},
				{"another repository", func(t *testing.T) []byte {
					return gql(t, prViewQuery, map[string]any{"owner": "other-org", "repo": "secret", "pr_number": 1})
				}, domain.DenyGraphQL},
				{"a mutation off the list", func(t *testing.T) []byte {
					return gql(t, `mutation { deleteIssue(input: {issueId: "I_issue"}) { clientMutationId } }`, nil)
				}, domain.DenyGraphQL},
				{"a merge", func(t *testing.T) []byte {
					return gql(t, `mutation { mergePullRequest(input: {pullRequestId: "PR_old"}) { clientMutationId } }`, nil)
				}, domain.DenyMerge},
			} {
				t.Run(c.name, func(t *testing.T) {
					g, f, _ := ghRig(t, try)
					code, reason := g.call(t, "POST", "/graphql", c.body(t))
					if _, taken := f.seen(); code != http.StatusForbidden || reason != string(c.reason) || len(taken) != 0 {
						t.Fatalf("got %d %q, GitHub took %v: want 403 %s and nothing taken", code, reason, taken, c.reason)
					}
				})
			}
		})
	}
}

const prViewQuery = `query PullRequestByNumber($owner: String!, $repo: String!, $pr_number: Int!) { repository(owner: $owner, name: $repo) { pullRequest(number: $pr_number) { id } } }`

// setForge changes how the forge answers its next lookups.
func setForge(f *pullForge, broken, hang bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken, f.hang = broken, hang
}

// checksCall sends gh pr checks' query of the pull request with node id and gives the answer.
func checksCall(t *testing.T, g *forgeRig, id string) (int, string) {
	t.Helper()
	return g.sendTo(t, "POST", "https://api.github.com/graphql", ghChecksOf(t, id))
}

// credentialOf is what GitHub's fake sees of each query it answers: three passed queries and one lookup make four. A
// Try's go to its shadow, which holds no credential of the proxy's.
func credentialOf(try bool) []string {
	if try {
		return slices.Repeat([]string{""}, 4)
	}
	return slices.Repeat([]string{"token " + value}, 4)
}

func TestANodeIsLookedUpOnceWithTheTasksOwnTokenAndRemembered(t *testing.T) {
	for run, try := range runs {
		t.Run(run, func(t *testing.T) { wantOneLookup(t, try) })
	}
}

func wantOneLookup(t *testing.T, try bool) {
	t.Helper()
	g, f, _ := ghRig(t, try)
	for range 3 {
		if code, text := checksCall(t, g, "PR_old"); code != http.StatusOK {
			t.Fatalf("%d %s, want it passed", code, text)
		}
	}
	lookups, _ := f.seen()
	if want := credentialOf(try); !slices.Equal(lookups, want) {
		t.Fatalf("GitHub was asked with %q, want %q: three passed queries and one lookup, each with the task's credential for a real run", lookups, want)
	}
}

// wantUnasked fails unless the checks query of PR_old is refused with the unasked reason, with nothing taken and within the lookup limit.
func wantUnasked(t *testing.T, g *forgeRig, f *pullForge) {
	t.Helper()
	start := time.Now()
	code, text := checksCall(t, g, "PR_old")
	_, taken := f.seen()
	if code != http.StatusForbidden || !strings.Contains(text, domain.NodeUnasked) || len(taken) != 0 || time.Since(start) > 5*time.Second {
		t.Fatalf("%d %q after %s, GitHub took %v: want a 403 that says %q, nothing taken, and no wait past the limit", code, text, time.Since(start), taken, domain.NodeUnasked)
	}
}

func TestANodeWhoseLookupFailsOrRunsOutOfTimeIsRefusedWithAReasonAndAskedAgain(t *testing.T) {
	was := proxy.SetLookupLimit(300 * time.Millisecond)
	t.Cleanup(func() { proxy.SetLookupLimit(was) })
	for run, try := range runs {
		for name, broken := range map[string]bool{"an error": true, "no answer": false} {
			t.Run(run+" with "+name, func(t *testing.T) {
				g, f, _ := ghRig(t, try)
				setForge(f, broken, !broken)
				wantUnasked(t, g, f)
				setForge(f, false, false)
				if code, text := checksCall(t, g, "PR_old"); code != http.StatusOK {
					t.Fatalf("asked again: %d %s, want it passed since a failure is not remembered", code, text)
				}
			})
		}
	}
}

func TestARefusedNodeSaysToReadThePullRequestByNumberInstead(t *testing.T) {
	for _, c := range []struct{ name, id string }{
		{"a pull request on another repository", "PR_elsewhere"},
		{"an issue", "I_issue"},
		{"an id GitHub does not know", "R_secret"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, _, _ := ghRig(t, false)
			_, text := checksCall(t, g, c.id)
			if !strings.Contains(text, "("+string(domain.DenyGraphQL)+": "+domain.NodeOffRepos+")") || !strings.Contains(text, domain.ReadPullByNumber) {
				t.Fatalf("refusal %q: want it to give %q", text, domain.NodeOffRepos)
			}
		})
	}
}
