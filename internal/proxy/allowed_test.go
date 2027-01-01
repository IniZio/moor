package proxy_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func readPolicy(version int, host string, allowed ...string) wire.Policy {
	git := withCred(rule("git", host, "GET|POST /{repo}.git/**", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack"),
		"github", wire.Inject{BasicUser: "x-access-token"})
	p := policy(version, git)
	for _, a := range append([]string{"example-org/shop-web"}, allowed...) {
		p.Allowed = append(p.Allowed, wire.Repo{Host: "github.com", Path: a})
	}
	return p
}

func sentToken(t *testing.T, body string) string {
	t.Helper()
	var seen http.Header
	_ = json.Unmarshal([]byte(body), &seen)
	b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(seen.Get("Authorization"), "Basic "))
	_, tok, _ := strings.Cut(string(b), ":")
	return tok
}

func (f *fakePortal) askedRepos() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.repos...)
}

func TestAnAllowedRepositoryIsFetchedWithATokenForItAloneAndNeverPushed(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	g.portal.set(readPolicy(1, host, "example-org/ui-kit"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	base := "http://" + host
	for _, c := range []struct{ method, path, token string }{
		{"GET", "/Example-Org/UI-Kit.git/info/refs?service=git-upload-pack", "read-example-org/ui-kit"},
		{"POST", "/example-org/ui-kit.git/git-upload-pack", "read-example-org/ui-kit"},
		{"GET", "/example-org/shop-web.git/info/refs?service=git-upload-pack", value},
	} {
		resp, body := do(t, g.client, c.method, base+c.path, nil)
		if resp.StatusCode != http.StatusOK || sentToken(t, body) != c.token {
			t.Errorf("%s %s: %s, the upstream got the wrong token", c.method, c.path, resp.Status)
		}
	}
	if got, want := g.portal.askedRepos(), []string{"example-org/ui-kit", ""}; !reflect.DeepEqual(got, want) {
		t.Errorf("the proxy asked for the repositories %q, want %q", got, want)
	}
	resp, body := do(t, g.client, "POST", base+"/example-org/ui-kit.git/git-receive-pack", nil)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "request_not_allowed" {
		t.Errorf("a push to an allowed repository that is not the task's: %s %s", resp.Status, body)
	}
}

func TestAFetchWithoutDotGitOfAListedRepositoryGetsItsToken(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	pol := readPolicy(1, host, "example-org/ui-kit")
	pol.Rules = append(pol.Rules, rule("public-git", host, "GET /**"))
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	base := "http://" + host
	for _, c := range []struct{ path, token string }{
		{"/example-org/ui-kit/info/refs?service=git-upload-pack", "read-example-org/ui-kit"},
		{"/example-org/shop-web/info/refs?service=git-upload-pack", value},
	} {
		resp, body := do(t, g.client, "GET", base+c.path, nil)
		if resp.StatusCode != http.StatusOK || sentToken(t, body) != c.token {
			t.Errorf("GET %s: %s, the upstream got the wrong token", c.path, resp.Status)
		}
	}
	resp, body := do(t, g.client, "POST", base+"/example-org/ui-kit/git-receive-pack", nil)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "request_not_allowed" {
		t.Errorf("a push without .git to an allowed repository that is not the task's: %s %s", resp.Status, body)
	}
}

func TestAFetchOffTheAllowedListSaysToAddItAndOffersNoAllow(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	g.portal.set(readPolicy(1, host, "example-org/ui-kit"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	want := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "example-org/lib"}, "", "git clone", "http://"+host+"/example-org/lib.git", false)
	resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/lib.git/info/refs?service=git-upload-pack", nil)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || body != want {
		t.Fatalf("a fetch off the list: %s %s, want 403 forge_not_granted with:\n%s", resp.Status, body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Entry != "" || r.Reason != "forge_not_granted" || r.Rule != "git" {
		t.Errorf("report %+v, want forge_not_granted on git with no entry", r)
	}
	if len(g.portal.askedFor()) != 0 {
		t.Errorf("the proxy asked for a value for a refused fetch")
	}
}

func TestARepositoryTakenOffTheListIsRefusedAtTheNextPolicy(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	g.portal.set(readPolicy(1, host, "example-org/ui-kit"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	refs := "http://" + host + "/example-org/ui-kit.git/info/refs"
	if resp, _ := do(t, g.client, "GET", refs, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("on the list: %s", resp.Status)
	}
	g.portal.set(readPolicy(2, host))
	waitFor(t, "the fetch refused", func() bool {
		resp, body := do(t, g.client, "GET", refs, nil)
		return resp.StatusCode == http.StatusForbidden && strings.Contains(body, "repository github.com/example-org/ui-kit:")
	})
}

func TestEachRepositorysTokenIsKeptApartAndReadAgainBeforeItExpires(t *testing.T) {
	for expires, asks := range map[time.Duration]int{time.Hour: 2, 30 * time.Second: 4} {
		if got := fetchesTwice(t, expires); got != asks {
			t.Errorf("tokens expiring in %s were read %d times for four requests on two repositories, want %d", expires, got, asks)
		}
	}
}

func fetchesTwice(t *testing.T, expires time.Duration) int {
	t.Helper()
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	g.portal.mu.Lock()
	g.portal.expires = time.Now().Add(expires)
	g.portal.mu.Unlock()
	g.portal.set(readPolicy(1, host, "example-org/ui-kit"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	for range 2 {
		for path, token := range map[string]string{"/example-org/ui-kit.git/info/refs": "read-example-org/ui-kit", "/example-org/shop-web.git/info/refs": value} {
			if resp, body := do(t, g.client, "GET", "http://"+host+path, nil); resp.StatusCode != http.StatusOK || sentToken(t, body) != token {
				t.Fatalf("%s: %s, or another repository's token", path, resp.Status)
			}
		}
	}
	return len(g.portal.askedFor())
}

func TestAPushToAnAllowedRepositoryOnAProtectedBranchIsRefusedByTheEntriesFirst(t *testing.T) {
	up := newGitServer(t)
	g := newRig(t, wire.Policy{})
	pol := readPolicy(1, localhost(up.srv), "example-org/ui-kit")
	pol.ProtectedBranches = []string{"release/*"}
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	push := func(repo string) *http.Response {
		body := bytes.NewReader(receivePack(t, gitCaps, create("refs/heads/release/1")))
		resp, err := g.client.Post("http://"+localhost(up.srv)+"/"+repo+".git/git-receive-pack", "application/x-git-receive-pack-request", body)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	if resp := push("example-org/ui-kit"); resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "request_not_allowed" {
		t.Errorf("a push to ui-kit's protected branch: %s %q, want 403 request_not_allowed", resp.Status, resp.Header.Get("X-Deny-Reason"))
	}
	if resp := push("example-org/shop-web"); resp.Header.Get("X-Deny-Reason") != "branch_protected" {
		t.Errorf("the same push to the task's own repository: %s %q, want branch_protected", resp.Status, resp.Header.Get("X-Deny-Reason"))
	}
	if bodies, _ := up.got(); len(bodies) != 0 {
		t.Errorf("%d refused pushes reached the server", len(bodies))
	}
}

func gitOnly(version int, host string, allowed ...string) wire.Policy {
	p := policy(version, withCred(rule("github-git", host, "GET|POST /{repo}.git/**"), "github", wire.Inject{BasicUser: "x-access-token"}))
	for _, a := range append([]string{"example-org/shop-web"}, allowed...) {
		p.Allowed = append(p.Allowed, wire.Repo{Host: "github.com", Path: a})
	}
	return p
}

func TestAFetchOfAnotherRepositoryWithNoAllowedEntrySaysWhatToAddInSettings(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	g.portal.set(gitOnly(1, host, "example-org/ui-kit"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	for repo, want := range map[string]string{
		"example-org/lib": "Narrowest line: permissions.forge: {example-org/lib: [read]}",
		"example-org/ui-kit": "example-org/ui-kit is in this task's read set, but no git rule names {allowed}, so the task cannot fetch it. " +
			"Add \"GET /{allowed}.git/info/refs\" and \"POST /{allowed}.git/git-upload-pack\" to the allow of rule github-git in Settings.",
	} {
		resp, body := do(t, g.client, "GET", "http://"+host+"/"+repo+".git/info/refs?service=git-upload-pack", nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, want) || strings.Contains(body, "may allow") {
			t.Errorf("a fetch of %s: %s %s, want 403 saying %q", repo, resp.Status, body, want)
		}
	}
	waitFor(t, "the reports", func() bool { return len(g.portal.reports()) == 2 })
	for _, r := range g.portal.reports() {
		if r.Entry != "" || (r.Detail == "") != (r.Reason == "forge_not_granted") {
			t.Errorf("report %+v, want no entry, and the advice as its detail or the forge's refusal", r)
		}
	}
}

// askedFetch fetches repo through a downloads rule that passes it with no credential, from a forge that answers every
// request 401, and gives the forge's host, the proxy's answer and its one report. A download the rule passes keeps the
// forge's own 401 and is not reported.
func askedFetch(t *testing.T, repo string) (string, *http.Response, string, wire.BlockedReport) {
	t.Helper()
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
	}))
	t.Cleanup(forge.Close)
	g := newRig(t, wire.Policy{})
	host := localhost(forge)
	pol := gitOnly(1, host, "example-org/ui-kit")
	pol.Rules = append(pol.Rules, rule("downloads", host, "GET /**"))
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	resp, body := do(t, g.client, "GET", "http://"+host+"/"+repo+".git/info/refs?service=git-upload-pack", nil)
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if resp, _ := do(t, g.client, "GET", "http://"+host+"/example-org/lib/releases/download/v1/lib.tgz", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a download the forge answered 401: %s, want the forge's own answer", resp.Status)
	}
	if n := len(g.portal.reports()); n != 1 {
		t.Errorf("%d reports after the forge's own 401, want 1", n)
	}
	return host, resp, body, g.portal.reports()[0]
}

func TestAFetchOffTheReadSetARuleWithoutTheCredentialPassesGetsTheFourLinesWhenTheForgeAsksForOne(t *testing.T) {
	host, resp, body, r := askedFetch(t, "example-org/lib")
	want := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "example-org/lib"}, "", "git clone", "http://"+host+"/example-org/lib.git", false)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" || resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || body != want {
		t.Errorf("a fetch the downloads rule passed and the forge answered 401: %s %q %q, want 403 forge_not_granted with:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	if r.Reason != "forge_not_granted" || r.Rule != "downloads" || r.Entry != "" || r.Path != "/example-org/lib.git/info/refs" {
		t.Errorf("report %+v, want forge_not_granted on downloads with no entry", r)
	}
}

func TestAFetchInTheReadSetARuleWithoutTheCredentialPassesSaysWhatToAddWhenTheForgeAsksForOne(t *testing.T) {
	host, resp, body, r := askedFetch(t, "example-org/ui-kit")
	advice := domain.NotRead("example-org/ui-kit", "github-git")
	want := "The organisation's policy refused GET " + host + " (request_not_allowed).\n" + advice + "\n"
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" || resp.Header.Get("X-Deny-Reason") != "request_not_allowed" || body != want {
		t.Errorf("a fetch the downloads rule passed and the forge answered 401: %s %q %q, want 403 request_not_allowed with:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	if r.Reason != "request_not_allowed" || r.Rule != "downloads" || r.Entry != "" || r.Detail != advice {
		t.Errorf("report %+v, want request_not_allowed on downloads with the advice as its detail", r)
	}
}
