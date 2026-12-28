package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// unreached is what a call that GitHub did not answer reads as.
const unreached = "moor could not reach GitHub"

// madeUpToken stands in for an installation token a fault can carry. It is no real secret.
const madeUpToken = "ghs_madeUpTokenForTests0001"

// gitHubFault is one way a call to GitHub fails, what develop's raw text told the reader, and the words it reads as now.
type gitHubFault struct {
	err    error
	before string // what develop's text told the reader, beside the URL, address or token it also carried
	words  string // what the reader is told now
}

func apiAnswer(status int, header http.Header) *http.Response {
	u := &url.URL{Scheme: "https", User: url.UserPassword("x-access-token", madeUpToken), Host: "10.1.2.3", Path: "/repos/example-org/shop-web"}
	return &http.Response{StatusCode: status, Header: header, Request: &http.Request{Method: http.MethodGet, URL: u}}
}

func apiFault(status int, message string) error {
	return fmt.Errorf("list the repositories at https://10.1.2.3/?token=%s: %w", madeUpToken, &github.ErrorResponse{Response: apiAnswer(status, http.Header{}), Message: message})
}

func gitFault(status int, header http.Header) error {
	return fmt.Errorf("list the refs of https://x-access-token:%s@10.1.2.3/example-org/shop-web.git: %w", madeUpToken,
		plumbing.NewUnexpectedError(&githttp.Err{Response: apiAnswer(status, header), Reason: "/var/lib/moor/x"}))
}

func gitHubFaults() map[string]gitHubFault {
	secondary := 42 * time.Second
	reset := github.Timestamp{Time: time.Now().Add(12 * time.Minute)}
	pastReset := &github.RateLimitError{Response: apiAnswer(403, http.Header{}), Message: "API rate limit exceeded"}
	dial := &url.Error{Op: "Get", URL: "https://x-access-token:" + madeUpToken + "@10.1.2.3/example-org/shop-web.git", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}}
	deadline := fmt.Errorf("list the refs of https://10.1.2.3/example-org/shop-web.git: %w", context.DeadlineExceeded)
	return map[string]gitHubFault{
		"401": {apiFault(401, "Bad credentials"), "status 401, Bad credentials", "GitHub answered 401, Bad credentials"},
		"403": {apiFault(403, "Resource not accessible by integration"), "status 403, Resource not accessible by integration", "GitHub answered 403, Resource not accessible by integration"},
		"404": {apiFault(404, "Not Found"), "status 404, Not Found", "GitHub answered 404, Not Found"},
		"422": {apiFault(422, "Validation Failed"), "status 422, Validation Failed", "GitHub answered 422, Validation Failed"},
		"a primary rate limit": {fmt.Errorf("list installations: %w", &github.RateLimitError{
			Rate: github.Rate{Limit: 5000, Reset: reset}, Response: apiAnswer(403, http.Header{}), Message: "API rate limit exceeded for installation ID 1.",
		}), "403 API rate limit exceeded, rate reset in 12m", "GitHub rate-limited moor and asked it to wait 12 minutes"},
		"a primary rate limit past its reset": {pastReset, "403 API rate limit exceeded", "GitHub rate-limited moor"},
		"a secondary rate limit": {fmt.Errorf("list installations: %w", &github.AbuseRateLimitError{
			Response: apiAnswer(403, http.Header{"Retry-After": {"42"}}), Message: "You have exceeded a secondary rate limit.", RetryAfter: &secondary,
		}), "403 secondary rate limit, retry after 42s", "GitHub rate-limited moor and asked it to wait 42 seconds"},
		"a secondary rate limit by git": {gitFault(429, http.Header{"Retry-After": {"30"}}), "status 429", "GitHub rate-limited moor and asked it to wait 30 seconds"},
		"500":                           {apiFault(500, "Server Error"), "status 500, Server Error", "GitHub answered 500"},
		"503":                           {apiFault(503, "No server is currently available"), "status 503", "GitHub answered 503"},
		"a dial error":                  {dial, "GitHub was not reached (dial, connection refused)", "moor could not reach GitHub"},
		"a context deadline":            {deadline, "GitHub was not reached in time", "moor could not reach GitHub"},
		"a git fault with a status":     {errGitHub500, "status 500", "GitHub answered 500"},
		"a git refusal with a status":   {fmt.Errorf("fetch https://10.1.2.3/example-org/shop-web.git: %w", transport.ErrAuthorizationFailed), "authorization failed (403)", "GitHub answered 403"},
		"a git fault without a status":  {fmt.Errorf("fetch https://10.1.2.3/example-org/shop-web.git: %w", errors.New("unexpected EOF")), "GitHub was not reached (EOF)", "moor could not reach GitHub"},
	}
}

// carriesNoAddress fails when words hold a URL, an address or the token.
func carriesNoAddress(t *testing.T, name, words string) {
	t.Helper()
	for _, leak := range []string{"://", "10.1.2.3", madeUpToken, "/var/lib"} {
		if strings.Contains(words, leak) {
			t.Errorf("%s reads %q, which holds %q", name, words, leak)
		}
	}
}

func TestEveryGitHubFaultReadsAsWhatGitHubTold(t *testing.T) {
	t.Parallel()
	for name, c := range gitHubFaults() {
		got := gitHubWords(c.err)
		if got != c.words {
			t.Errorf("%s reads %q, want %q (develop told: %s)", name, got, c.words, c.before)
		}
		carriesNoAddress(t, name, got)
	}
}

func TestEveryGitHubFaultRefusesAReadSetWithWhatGitHubTold(t *testing.T) {
	t.Parallel()
	const why = "the submodules example-org/shop-web declares on its default branch could not be read from GitHub"
	for name, c := range gitHubFaults() {
		got := gitHubRefused(context.Background(), why, c.err)
		// The refusal already says GitHub could not be read, so it adds nothing when GitHub did not answer.
		want := why + ": " + c.words
		if c.words == unreached {
			want = why
		}
		var refused *domain.RefusedError
		if !errors.As(got, &refused) || refused.Reason != want {
			t.Errorf("%s refuses with %q, want %q (develop told: %s)", name, got.Reason, want, c.before)
		}
		carriesNoAddress(t, name, got.Reason)
	}
}
