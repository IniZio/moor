package proxy_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// nestedSend sends one request from a nested container of the task's Box: it reaches the proxy's redirected listener,
// as the Box redirects it, and not the proxy the agent's shell has.
func nestedSend(t *testing.T, g *forgeRig, method, u string, body []byte) (int, string) {
	t.Helper()
	return nestedSendWith(t, g, method, u, body, nil)
}

// nestedSendHeader is nestedSend of a request with no body and header.
func nestedSendHeader(t *testing.T, g *forgeRig, method, u string, header http.Header) (int, string) {
	t.Helper()
	return nestedSendWith(t, g, method, u, nil, header)
}

func nestedSendWith(t *testing.T, g *forgeRig, method, u string, body []byte, header http.Header) (int, string) {
	t.Helper()
	addr := redirectedTLS(t, g.rig, loopback, 443)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{RootCAs: g.client.Transport.(*http.Transport).TLSClientConfig.RootCAs},
	}}
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("X-Deny-Reason") + " " + string(b)
}

// A nested container runs code the agent did not write: a measured task's read from it goes on to GitHub, with no
// credential, and a write from it is refused. Neither reaches a copy.
func TestARequestOfANestedContainerOfAMeasuredTaskReachesNoCopy(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	if code, got := nestedSend(t, g, http.MethodGet, "https://api.github.com/repos/example-org/shop-web/pulls/3", nil); code != http.StatusCreated {
		t.Errorf("a nested read: %d %q, want GitHub's answer", code, got)
	}
	if n, auths := g.forge.calls(), g.forge.authorizations(); n != 1 || !slices.Equal(auths, []string{""}) {
		t.Errorf("GitHub saw %d requests with Authorization %q, want the one read, with none", n, auths)
	}
	if code, got := nestedSend(t, g, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")); code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
		t.Errorf("a nested write: %d %q, want shadow_unsimulated", code, got)
	}
	if n := g.forge.calls(); n != 1 {
		t.Errorf("GitHub saw %d requests, want the read alone", n)
	}
	if opens, calls := copies.seen(); len(opens)+len(calls) != 0 {
		t.Errorf("the copies saw %q %q, want nothing", opens, calls)
	}
}

// A portal of this release sends a list of copies and no read_only. The own-pull guard stands for a real task, which has
// no copy: the edit of a pull request of the list reaches its copy, and GitHub is not asked who authored it.
func TestAPullRequestEditOfATaskWithCopiesIsJudgedByNoGuardAndReachesItsCopy(t *testing.T) {
	pol := copiesPolicy()
	pol.ReadOnly = false
	pol.Rules[0].Allow = append(pol.Rules[0].Allow, "PATCH /repos/{allowed}/**")
	copies := &fakeCopies{}
	g := copiesRig(t, pol, copies)
	for _, repo := range []string{"example-org/shop-web", uiRepo} {
		if code, got := g.sendTo(t, http.MethodPatch, "https://api.github.com/repos/"+repo+"/pulls/3", []byte(`{"state":"closed"}`)); code != http.StatusCreated {
			t.Errorf("an edit of %s's pull request: %d %q, want the copy's answer", repo, code, got)
		}
	}
	want := []string{"example-org/shop-web: PATCH /api.github.com/repos/example-org/shop-web/pulls/3", uiRepo + ": PATCH /api.github.com/repos/" + uiRepo + "/pulls/3"}
	if _, calls := copies.seen(); !slices.Equal(calls, want) {
		t.Errorf("the copies saw\n%q\nwant\n%q", calls, want)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none: not even a lookup of the author", n)
	}
}

// A copy takes no credential: whatever the task sent, GitHub's or its own, the copy sees none.
func TestARequestSentToACopyCarriesNoAuthorization(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	for _, u := range []string{
		"https://api.github.com/repos/example-org/shop-web/pulls/3",
		"https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack",
	} {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "token the-agents-own")
		resp, err := g.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("GET %s: %d, want the copy's answer", u, resp.StatusCode)
		}
	}
	copies.mu.Lock()
	defer copies.mu.Unlock()
	if !slices.Equal(copies.auths, []string{"", ""}) {
		t.Errorf("the copies saw Authorization %q, want none on both requests", copies.auths)
	}
}
