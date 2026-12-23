package shadowforge_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// access sets the task's pull request access on a copy.
func access(a domain.AreaAccess) func(*shadowforge.Seed) {
	return func(s *shadowforge.Seed) { s.PullRequests = a }
}

// The answers of GitHub to an app whose token lacks pull requests: write, as an installed GitHub App gets them. The
// documentation_url is the one of the endpoint the call went to.
const (
	githubForbidden = "Resource not accessible by integration"
	docOpen         = "https://docs.github.com/rest/pulls/pulls#create-a-pull-request"
	docComment      = "https://docs.github.com/rest/issues/comments#create-an-issue-comment"
	docReview       = "https://docs.github.com/rest/pulls/reviews#create-a-review-for-a-pull-request"
)

// wantForbidden checks a REST answer of GitHub's own 403 for a token without the permission, counted as a refusal.
func wantForbidden(t *testing.T, what string, rec *httptest.ResponseRecorder, doc string) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s: %v: %s", what, err, rec.Body)
	}
	want := map[string]any{"message": githubForbidden, "documentation_url": doc, "status": "403"}
	if rec.Code != http.StatusForbidden || !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %d %s, want 403 %v", what, rec.Code, rec.Body, want)
	}
	if h := rec.Header().Get("X-Deny-Reason"); h != string(domain.DenyForge) {
		t.Errorf("%s: X-Deny-Reason %q, want %q", what, h, domain.DenyForge)
	}
}

// wantNothingKept checks the store holds what it held at version v, and that a copy that may write gets pull request
// number next, so the refusals used none.
func wantNothingKept(t *testing.T, a *arm, v int64, next int) {
	t.Helper()
	if got := a.store.get().Version; got != v {
		t.Errorf("the store is at version %d after the refusals, want %d", got, v)
	}
	sh, _ := a.mustOpen(t, a.view(), access(domain.AccessWrite))
	rec := openPull(sh, "later")
	var p struct{ Number int }
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != http.StatusCreated || p.Number != next {
		t.Errorf("a copy with write opened %d %s, want pull request %d", rec.Code, rec.Body, next)
	}
}

var noWrite = map[string]domain.AreaAccess{"no access": "", "read": domain.AccessRead}

// A copy whose task has no pull request write refuses to open one, as GitHub does, and keeps nothing of it.
func TestACopyWithoutPullRequestWriteRefusesToOpenOne(t *testing.T) {
	for name, level := range noWrite {
		t.Run(name, func(t *testing.T) {
			a := newArm(t)
			sh, url := a.mustOpen(t, a.view(), access(level))
			pushFix(t, url)
			v := a.store.get().Version
			wantForbidden(t, "open", openPull(sh, "no"), docOpen)
			wantNothingKept(t, a, v, 42)
		})
	}
}

// The same for a comment and a review on a pull request of the copy, which a copy with write opened.
func TestACopyWithoutPullRequestWriteRefusesACommentAndAReview(t *testing.T) {
	for name, level := range noWrite {
		t.Run(name, func(t *testing.T) {
			a := newArm(t)
			w, url := a.mustOpen(t, a.view(), access(domain.AccessWrite))
			pushFix(t, url)
			if rec := openPull(w, "yes"); rec.Code != http.StatusCreated {
				t.Fatalf("open: %d %s", rec.Code, rec.Body)
			}
			sh, _ := a.mustOpen(t, a.view(), access(level))
			v := a.store.get().Version
			wantForbidden(t, "comment", call(sh, http.MethodPost, "/repos/acme/shop/issues/42/comments", `{"body":"no"}`), docComment)
			wantForbidden(t, "review", call(sh, http.MethodPost, "/repos/acme/shop/pulls/42/reviews", `{"body":"no","event":"APPROVE"}`), docReview)
			// a refusal comes before a body that would fail, as GitHub answers a token before it reads the call
			wantForbidden(t, "comment, bad body", call(sh, http.MethodPost, "/repos/acme/shop/issues/42/comments", "not json"), docComment)
			if m := a.store.get().Made; len(m.Pulls) != 1 || len(m.Pulls[0].Comments) != 0 || len(m.Pulls[0].Reviews) != 0 {
				t.Errorf("the store holds %+v, want the pull request alone", m.Pulls)
			}
			wantNothingKept(t, a, v, 43)
		})
	}
}

// graphqlForbidden checks GitHub's answer of a GraphQL mutation to an app without the permission: a FORBIDDEN error at
// the mutation, whose field is null.
func graphqlForbidden(t *testing.T, sh *shadowforge.Shadow, field, query string) {
	t.Helper()
	rec := call(sh, http.MethodPost, "/graphql", query)
	var got struct {
		Data   map[string]any
		Errors []struct {
			Type, Message string
			Path          []string
			Extensions    map[string]any
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s: %v: %s", field, err, rec.Body)
	}
	if v, ok := got.Data[field]; !ok || v != nil {
		t.Errorf("%s: data %v, want %s null", field, got.Data, field)
	}
	if len(got.Errors) != 1 || got.Errors[0].Type != "FORBIDDEN" || got.Errors[0].Message != githubForbidden ||
		!reflect.DeepEqual(got.Errors[0].Path, []string{field}) || got.Errors[0].Extensions["saml_failure"] != false {
		t.Errorf("%s: errors %+v, want one FORBIDDEN %q at %s", field, got.Errors, githubForbidden, field)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("%s: status %d, want 200, as GitHub answers a GraphQL error", field, rec.Code)
	}
	if h := rec.Header().Get("X-Deny-Reason"); h != string(domain.DenyForge) {
		t.Errorf("%s: X-Deny-Reason %q, want %q", field, h, domain.DenyForge)
	}
}

// The same for the GraphQL mutations the copy simulates.
func TestACopyWithoutPullRequestWriteRefusesTheGraphQLMutations(t *testing.T) {
	for name, level := range noWrite {
		t.Run(name, func(t *testing.T) {
			a := newArm(t)
			w, url := a.mustOpen(t, a.view(), access(domain.AccessWrite))
			pushFix(t, url)
			if rec := openPull(w, "yes"); rec.Code != http.StatusCreated {
				t.Fatalf("open: %d %s", rec.Code, rec.Body)
			}
			sh, _ := a.mustOpen(t, a.view(), access(level))
			v := a.store.get().Version
			graphqlForbidden(t, sh, "createPullRequest", `{"query":"mutation { createPullRequest(input: {repositoryId: \"R_1\", title: \"no\", headRefName: \"try/fix\", baseRefName: \"main\"}) { pullRequest { number } } }"}`)
			graphqlForbidden(t, sh, "addComment", `{"query":"mutation($id: ID!) { addComment(input: {subjectId: $id, body: \"no\"}) { commentEdge { node { id } } } }","variables":{"id":"SHADOW_PR_42"}}`)
			graphqlForbidden(t, sh, "review", `{"query":"mutation($id: ID!) { review: addPullRequestReview(input: {pullRequestId: $id, body: \"no\", event: APPROVE}) { pullRequestReview { id } } }","variables":{"id":"SHADOW_PR_42"}}`)
			wantNothingKept(t, a, v, 43)
		})
	}
}

// A refusal changes no read, and a copy with write behaves as it did.
func TestACopyWithoutPullRequestWriteStillReadsAndAWriterWrites(t *testing.T) {
	a := newArm(t)
	w, url := a.mustOpen(t, a.view(), access(domain.AccessWrite))
	pushFix(t, url)
	if rec := openPull(w, "yes"); rec.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	if rec := call(w, http.MethodPost, "/repos/acme/shop/issues/42/comments", `{"body":"fine"}`); rec.Code != http.StatusCreated {
		t.Errorf("a comment of a copy with write: %d %s", rec.Code, rec.Body)
	}
	if rec := call(w, http.MethodPost, "/repos/acme/shop/pulls/42/reviews", `{"body":"fine","event":"COMMENT"}`); rec.Code != http.StatusCreated {
		t.Errorf("a review of a copy with write: %d %s", rec.Code, rec.Body)
	}
	r, _ := a.mustOpen(t, a.view(), access(domain.AccessRead))
	if got := pullTitle(t, r, 42); got != "yes" {
		t.Errorf("a copy with read sees pull request 42 %q, want yes", got)
	}
	rec := call(r, http.MethodGet, "/repos/acme/shop/issues/42/comments", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fine") {
		t.Errorf("a copy with read lists comments: %d %s", rec.Code, rec.Body)
	}
}

// A pin with no ref pins the default branch: it starts at the commit, in every copy over the store, after GitHub's
// default branch moved on.
func TestAPinWithNoRefStartsTheDefaultBranchAtItsCommit(t *testing.T) {
	a := newArm(t)
	old := head(t, a.up, "refs/heads/main")
	a.move(t)
	pin := func(s *shadowforge.Seed) { s.Commit = old }
	_, ua := a.mustOpen(t, a.view(), pin)
	if got := refs(t, ua)["refs/heads/main"]; got != old {
		t.Errorf("the copy has main at %s, want the pinned %s", got, old)
	}
	if got := seedRefs(a.store.get())["refs/heads/main"]; got != old {
		t.Errorf("the stored seed has main at %s, want the pinned %s", got, old)
	}
	_, ub := a.mustOpen(t, a.view(), pin)
	if got := refs(t, ub)["refs/heads/main"]; got != old {
		t.Errorf("the second copy has main at %s, want the pinned %s", got, old)
	}
}
