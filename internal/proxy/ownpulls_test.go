package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// pullForge is GitHub for a task that may close pull requests moor opened: it answers a node lookup from nodes,
// and takes every write, which it records.
type pullForge struct {
	mu       sync.Mutex
	nodes    map[string]string
	broken   bool
	hang     bool
	lookups  []string
	taken    []string
	stop     chan struct{}
	released bool
}

// release lets every call that hangs go, so the server that holds them can close.
func (f *pullForge) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.released {
		f.released = true
		close(f.stopped())
	}
}

// stopped is the channel release closes. The caller holds mu.
func (f *pullForge) stopped() chan struct{} {
	if f.stop == nil {
		f.stop = make(chan struct{})
	}
	return f.stop
}

func (f *pullForge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	var env struct{ Query string }
	_ = json.Unmarshal(body, &env)
	if r.URL.Path == "/graphql" && !strings.HasPrefix(strings.TrimSpace(env.Query), "mutation") {
		f.lookups = append(f.lookups, r.Header.Get("Authorization"))
		if f.hang {
			stop := f.stopped()
			f.mu.Unlock()
			select {
			case <-r.Context().Done():
			case <-stop:
			}
			f.mu.Lock()
			return
		}
		if f.broken {
			http.Error(w, `{"message":"Server Error"}`, http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, f.lookup(body))
		return
	}
	f.taken = append(f.taken, r.Method+" "+r.URL.Path)
	if strings.Contains(env.Query, "createPullRequest") {
		_, _ = io.WriteString(w, `{"data":{"createPullRequest":{"pullRequest":{"id":"PR_mine","url":"https://github.com/example-org/shop-web/pull/30"}}}}`)
		return
	}
	_, _ = io.WriteString(w, `{"data":{}}`)
}

// lookup is the answer to a lookup of a pull request by node id, or by repository and number.
func (f *pullForge) lookup(body []byte) string {
	if pull, ok := f.byNumber(body); ok {
		return `{"data":{"repository":{"pullRequest":` + pull + `}}}`
	}
	for id, node := range f.nodes {
		if strings.Contains(string(body), id) {
			return `{"data":{"node":` + node + `}}`
		}
	}
	return `{"data":{"node":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a node"}]}`
}

// byNumber answers a lookup of a pull request by its repository and number from the node at that address.
func (f *pullForge) byNumber(body []byte) (string, bool) {
	var q struct {
		Variables struct {
			Owner, Name string
			Number      int
		}
	}
	if json.Unmarshal(body, &q) != nil || q.Variables.Number == 0 {
		return "", false
	}
	address := fmt.Sprintf("https://github.com/%s/%s/pull/%d", q.Variables.Owner, q.Variables.Name, q.Variables.Number)
	for _, node := range f.nodes {
		if strings.Contains(strings.ToLower(node), `"url":"`+strings.ToLower(address)+`"`) {
			return node, true
		}
	}
	return "null", true
}

func (f *pullForge) seen() (lookups, taken []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.lookups...), append([]string(nil), f.taken...)
}

const (
	ownPull     = "https://github.com/Example-Org/shop-web/pull/12"
	pullNotOurs = "pull_not_own"
	ghClose     = `mutation PullRequestClose($input:ClosePullRequestInput!){closePullRequest(input: $input){pullRequest{id}}}`
	ghReopen    = `mutation PullRequestReopen($input:ReopenPullRequestInput!){reopenPullRequest(input: $input){pullRequest{id}}}`
	ghEdit      = `mutation PullRequestUpdate($input:UpdatePullRequestInput!){updatePullRequest(input: $input){__typename}}`
	ghDraft     = `mutation ConvertPullRequestToDraft($input:ConvertPullRequestToDraftInput!){convertPullRequestToDraft(input: $input){pullRequest{id}}}`
)

// pullNodes are the pull requests GitHub knows: PR_old an earlier task opened, PR_human someone
// else's, PR_elsewhere one of the same number on another repository, and I_issue an issue.
var pullNodes = map[string]string{
	"PR_old":       `{"__typename":"PullRequest","url":"https://github.com/example-org/shop-web/pull/12"}`,
	"PR_human":     `{"__typename":"PullRequest","url":"https://github.com/example-org/shop-web/pull/14"}`,
	"PR_elsewhere": `{"__typename":"PullRequest","url":"https://github.com/other-org/shop-web/pull/12"}`,
	"I_issue":      `{"__typename":"Issue","url":"https://github.com/example-org/shop-web/issues/12"}`,
	"PR_bot":       `{"__typename":"PullRequest","url":"https://github.com/example-org/shop-web/pull/16","viewerDidAuthor":true}`,
	"PR_peer":      `{"__typename":"PullRequest","url":"https://github.com/example-org/shop-web/pull/18","viewerDidAuthor":false}`,
}

var closeList = []string{"createPullRequest", "updatePullRequest", "closePullRequest", "reopenPullRequest", "addComment"}

// editList adds the other edits of a pull request and the writes that leave one's own fields alone.
var editList = append(slices.Clone(closeList), "markPullRequestReadyForReview", "convertPullRequestToDraft",
	"addPullRequestReview", "addLabelsToLabelable")

// pullRig runs the proxy for a task on example-org/shop-web where an earlier task opened ownPull, with a GitHub rule that
// passes the listed mutations and PATCH of a pull request.
func pullRig(t *testing.T, mutations []string) (*forgeRig, *pullForge) {
	t.Helper()
	f := &pullForge{nodes: pullNodes}
	up := httptest.NewTLSServer(f)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) { c.Upstream = &tls.Config{RootCAs: roots, ServerName: "example.com"} })
	proxy.ForgeAt(g.p, hostPort(up))
	gh := withCred(rule("github", "api.github.com", "POST /graphql", "POST /repos/{repo}/**", "PATCH /repos/{repo}/pulls/*"),
		"github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	gh.GraphQLMutations = mutations
	pol := policy(1, gh)
	pol.OwnPulls = []string{ownPull}
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	return &forgeRig{rig: g}, f
}

func (g *forgeRig) call(t *testing.T, method, path string, body []byte) (int, string) {
	t.Helper()
	code, text := g.sendTo(t, method, "https://api.github.com"+path, body)
	reason, _, _ := strings.Cut(text, " ")
	return code, reason
}

func gql(t *testing.T, query string, vars map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func input(in map[string]any) map[string]any { return map[string]any{"input": in} }

// refusedUnseen fails unless the call was refused as a close of another's pull request and GitHub took nothing.
func refusedUnseen(t *testing.T, f *pullForge, code int, reason string) {
	t.Helper()
	if _, taken := f.seen(); code != http.StatusForbidden || reason != pullNotOurs || len(taken) != 0 {
		t.Fatalf("got %d %q, GitHub took %v: want 403 %s and nothing taken", code, reason, taken, pullNotOurs)
	}
}

func TestATaskClosesAPullRequestAnEarlierTaskOpened(t *testing.T) {
	g, f := pullRig(t, closeList)
	for range 2 {
		if code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_old"}))); code != http.StatusOK {
			t.Fatalf("close: %d %s", code, reason)
		}
	}
	lookups, taken := f.seen()
	if len(taken) != 2 || len(lookups) != 1 || lookups[0] != "token "+value {
		t.Fatalf("GitHub took %v and was asked %v: want both closes and one lookup with the task's credential", taken, lookups)
	}
}

func TestATaskClosesAPullRequestItOpenedWithNoLookup(t *testing.T) {
	g, f := pullRig(t, closeList)
	if code, _ := g.call(t, "POST", "/graphql", gql(t, ghCreatePR, input(map[string]any{"repositoryId": "R_1", "title": "Bump lodash"}))); code != http.StatusOK {
		t.Fatalf("create: %d", code)
	}
	waitFor(t, "the pull request's output", func() bool { return len(g.portal.outputReports()) == 1 })
	if code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_mine"}))); code != http.StatusOK {
		t.Fatalf("close by node id: %d %s", code, reason)
	}
	if code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/30", []byte(`{"state":"closed"}`)); code != http.StatusOK {
		t.Fatalf("close by REST: %d %s", code, reason)
	}
	if lookups, taken := f.seen(); len(lookups) != 0 || len(taken) != 3 {
		t.Fatalf("GitHub took %v and was asked %v", taken, lookups)
	}
}

func TestATaskCannotCloseAPullRequestMoorDidNotOpen(t *testing.T) {
	g, f := pullRig(t, closeList)
	code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_human"})))
	refusedUnseen(t, f, code, reason)
}

func TestACloseOffTheRulesListIsRefusedAsBefore(t *testing.T) {
	g, f := pullRig(t, []string{"createPullRequest", "updatePullRequest"})
	code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_old"})))
	if _, taken := f.seen(); code != http.StatusForbidden || reason != string(domain.DenyGraphQL) || len(taken) != 0 {
		t.Fatalf("got %d %q, GitHub took %v", code, reason, taken)
	}
}

func TestAnEditThatSetsStateIsJudgedAsAClose(t *testing.T) {
	for _, c := range []struct {
		name string
		body func(t *testing.T) []byte
	}{
		{"as a variable", func(t *testing.T) []byte {
			return gql(t, ghEdit, input(map[string]any{"pullRequestId": "PR_human", "state": "CLOSED"}))
		}},
		{"as an inline literal", func(t *testing.T) []byte {
			return gql(t, `mutation { updatePullRequest(input: {pullRequestId: "PR_human", state: CLOSED}) { __typename } }`, nil)
		}},
		{"under an alias", func(t *testing.T) []byte {
			return gql(t, `mutation { addComment: updatePullRequest(input: {pullRequestId: "PR_human", state: CLOSED}) { __typename } }`, nil)
		}},
		{"with each field a variable", func(t *testing.T) []byte {
			return gql(t, `mutation($id: ID!, $s: PullRequestUpdateState) { updatePullRequest(input: {pullRequestId: $id, state: $s}) { __typename } }`,
				map[string]any{"id": "PR_human", "s": "CLOSED"})
		}},
		{"in a fragment", func(t *testing.T) []byte {
			return gql(t, `mutation { ...F } fragment F on Mutation { updatePullRequest(input: {pullRequestId: "PR_human", state: CLOSED}) { __typename } }`, nil)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, f := pullRig(t, closeList)
			code, reason := g.call(t, "POST", "/graphql", c.body(t))
			refusedUnseen(t, f, code, reason)
		})
	}
}

func TestAnEditThatLeavesStateIsRefusedOnAPullRequestMoorDidNotOpen(t *testing.T) {
	for name, body := range map[string][]byte{
		"as a variable": gql(t, ghEdit, input(map[string]any{"pullRequestId": "PR_human", "title": "Better title", "body": "More"})),
		"inline":        gql(t, `mutation { updatePullRequest(input: {pullRequestId: "PR_human", title: "Better title"}) { __typename } }`, nil),
	} {
		t.Run(name, func(t *testing.T) {
			g, f := pullRig(t, closeList)
			code, reason := g.call(t, "POST", "/graphql", body)
			refusedUnseen(t, f, code, reason)
		})
	}
}

func TestAnEditOfAPullRequestMoorOpenedIsForwarded(t *testing.T) {
	g, f := pullRig(t, closeList)
	for _, in := range []map[string]any{
		{"pullRequestId": "PR_old", "title": "Better title", "body": "More"},
		{"pullRequestId": "PR_old", "state": "CLOSED"},
	} {
		if code, reason := g.call(t, "POST", "/graphql", gql(t, ghEdit, input(in))); code != http.StatusOK {
			t.Fatalf("edit of moor's own %v: %d %s", in, code, reason)
		}
	}
	if lookups, taken := f.seen(); len(taken) != 2 || len(lookups) != 1 {
		t.Fatalf("GitHub took %v and was asked %v", taken, lookups)
	}
}

func TestReadyAndDraftAreEditsOfAPullRequest(t *testing.T) {
	for _, c := range []struct{ name, query string }{{"ready for review", ghReady}, {"back to draft", ghDraft}} {
		t.Run(c.name, func(t *testing.T) {
			g, f := pullRig(t, editList)
			code, reason := g.call(t, "POST", "/graphql", gql(t, c.query, input(map[string]any{"pullRequestId": "PR_human"})))
			refusedUnseen(t, f, code, reason)
			if code, reason := g.call(t, "POST", "/graphql", gql(t, c.query, input(map[string]any{"pullRequestId": "PR_old"}))); code != http.StatusOK {
				t.Fatalf("moor's own: %d %s", code, reason)
			}
			if _, taken := f.seen(); len(taken) != 1 {
				t.Fatalf("GitHub took %v: want only moor's own", taken)
			}
		})
	}
}

func TestACommentAReviewAndALabelPassOnAnyPullRequestWithNoLookup(t *testing.T) {
	g, f := pullRig(t, editList)
	for _, body := range [][]byte{
		gql(t, `mutation { addComment(input: {subjectId: "PR_human", body: "Hi"}) { clientMutationId } }`, nil),
		gql(t, `mutation { addPullRequestReview(input: {pullRequestId: "PR_human", body: "Hi"}) { clientMutationId } }`, nil),
		gql(t, `mutation { addLabelsToLabelable(input: {labelableId: "PR_human", labelIds: ["L_1"]}) { clientMutationId } }`, nil),
	} {
		if code, reason := g.call(t, "POST", "/graphql", body); code != http.StatusOK {
			t.Fatalf("%s: %d %s", body, code, reason)
		}
	}
	if lookups, taken := f.seen(); len(taken) != 3 || len(lookups) != 0 {
		t.Fatalf("GitHub took %v and was asked %v: want all three and no lookup", taken, lookups)
	}
}

func TestAForeignCloseBesideAnAllowedEditRefusesTheWholeRequest(t *testing.T) {
	g, f := pullRig(t, closeList)
	code, reason := g.call(t, "POST", "/graphql", gql(t, `mutation {
		addComment(input: {subjectId: "PR_old", body: "Superseded"}) { clientMutationId }
		closePullRequest(input: {pullRequestId: "PR_human"}) { clientMutationId } }`, nil))
	refusedUnseen(t, f, code, reason)
}

func TestACloseWhoseTargetCannotBeKnownIsRefused(t *testing.T) {
	for _, c := range []struct {
		name   string
		broken bool
		body   string
	}{
		{"the lookup fails", true, `{"pullRequestId":"PR_old"}`},
		{"an unknown node", false, `{"pullRequestId":"PR_gone"}`},
		{"a node that is an issue", false, `{"pullRequestId":"I_issue"}`},
		{"no input", false, `null`},
		{"an id that is not a string", false, `{"pullRequestId":12}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, f := pullRig(t, closeList)
			f.mu.Lock()
			f.broken = c.broken
			f.mu.Unlock()
			body := []byte(`{"query":"` + strings.ReplaceAll(ghClose, `"`, `\"`) + `","variables":{"input":` + c.body + `}}`)
			code, reason := g.call(t, "POST", "/graphql", body)
			refusedUnseen(t, f, code, reason)
		})
	}
	t.Run("an input the request never gives", func(t *testing.T) {
		g, f := pullRig(t, closeList)
		code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, nil))
		refusedUnseen(t, f, code, reason)
	})
}

func TestARESTEditIsJudgedAsAClose(t *testing.T) {
	g, f := pullRig(t, closeList)
	if code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/12", []byte(`{"state":"closed"}`)); code != http.StatusOK {
		t.Fatalf("moor's own: %d %s", code, reason)
	}
	if code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/12", []byte(`{"title":"x"}`)); code != http.StatusOK {
		t.Fatalf("moor's own, an edit that leaves state: %d %s", code, reason)
	}
	for _, body := range []string{`{"state":"closed"}`, `{"title":"x"}`, `{"base":"main","draft":false}`} {
		code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/14", []byte(body))
		if _, taken := f.seen(); code != http.StatusForbidden || reason != pullNotOurs || len(taken) != 2 {
			t.Fatalf("someone else's %s: %d %q, GitHub took %v", body, code, reason, taken)
		}
	}
}

func TestAPullRequestOfAnotherRepositoryWithTheSameNumberIsNotOwn(t *testing.T) {
	g, f := pullRig(t, closeList)
	code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_elsewhere"})))
	refusedUnseen(t, f, code, reason)
}

func TestAReopenIsJudgedAsAClose(t *testing.T) {
	g, f := pullRig(t, closeList)
	code, reason := g.call(t, "POST", "/graphql", gql(t, ghReopen, input(map[string]any{"pullRequestId": "PR_human"})))
	refusedUnseen(t, f, code, reason)
	if code, reason := g.call(t, "POST", "/graphql", gql(t, ghReopen, input(map[string]any{"pullRequestId": "PR_old"}))); code != http.StatusOK {
		t.Fatalf("reopen moor's own: %d %s", code, reason)
	}
}

func TestATaskChangesAPullRequestItsGitHubAccountAuthoredOffTheRecordWithOneLookup(t *testing.T) {
	g, f := pullRig(t, closeList)
	if code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_bot"}))); code != http.StatusOK {
		t.Fatalf("close: %d %s", code, reason)
	}
	if code, reason := g.call(t, "POST", "/graphql", gql(t, ghEdit, input(map[string]any{"pullRequestId": "PR_bot", "title": "Superseded"}))); code != http.StatusOK {
		t.Fatalf("edit: %d %s", code, reason)
	}
	if code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/16", []byte(`{"state":"open"}`)); code != http.StatusOK {
		t.Fatalf("REST: %d %s", code, reason)
	}
	if lookups, taken := f.seen(); len(taken) != 3 || len(lookups) != 1 || lookups[0] != "token "+value {
		t.Fatalf("GitHub took %v and was asked %v: want all three and one lookup with the task's credential", taken, lookups)
	}
}

func TestAPullRequestOffTheRecordItsAccountDidNotAuthorIsRefused(t *testing.T) {
	for _, id := range []string{"PR_peer", "PR_human"} {
		t.Run(id, func(t *testing.T) {
			g, f := pullRig(t, closeList)
			code, reason := g.call(t, "POST", "/graphql", gql(t, ghClose, input(map[string]any{"pullRequestId": id})))
			refusedUnseen(t, f, code, reason)
		})
	}
}

func TestAPullRequestItsAccountAuthoredIsRefusedWhenGitHubCannotSay(t *testing.T) {
	for _, c := range []struct{ name, method, path string }{
		{"by node id", "POST", "/graphql"},
		{"by REST", "PATCH", "/repos/example-org/shop-web/pulls/16"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, f := pullRig(t, closeList)
			f.mu.Lock()
			f.broken = true
			f.mu.Unlock()
			body := []byte(`{"state":"closed"}`)
			if c.method == "POST" {
				body = gql(t, ghClose, input(map[string]any{"pullRequestId": "PR_bot"}))
			}
			code, reason := g.call(t, c.method, c.path, body)
			refusedUnseen(t, f, code, reason)
		})
	}
}

func TestARESTEditOffTheRecordPassesOnlyWhenItsAccountAuthoredIt(t *testing.T) {
	g, f := pullRig(t, closeList)
	for range 2 {
		if code, reason := g.call(t, "PATCH", "/repos/Example-Org/shop-web/pulls/16", []byte(`{"state":"closed"}`)); code != http.StatusOK {
			t.Fatalf("authored: %d %s", code, reason)
		}
	}
	for _, n := range []string{"18", "14", "99"} {
		code, reason := g.call(t, "PATCH", "/repos/example-org/shop-web/pulls/"+n, []byte(`{"state":"closed"}`))
		if _, taken := f.seen(); code != http.StatusForbidden || reason != pullNotOurs || len(taken) != 2 {
			t.Fatalf("#%s: %d %q, GitHub took %v", n, code, reason, taken)
		}
	}
	if lookups, _ := f.seen(); len(lookups) != 4 {
		t.Fatalf("GitHub was asked %d times: want one lookup per pull request", len(lookups))
	}
}
