package proxy_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// uiRepo is the second repository of the measured task's copies. Its name starts with the task's own repository's name.
const uiRepo = "example-org/shop-web-ui"

// fakeCopies opens one fake copy for each repository: it records each open with the copy's start, access and token, and
// each request a copy answers, under the copy's repository. hold, when it names a repository, holds that open until the
// channel closes.
type fakeCopies struct {
	mu    sync.Mutex
	opens []string
	calls []string
	// auths is the Authorization header of each request a copy answered.
	auths []string
	hold  map[string]chan struct{}
	// entered gets the repository of each held open as it starts.
	entered chan string
	took    time.Duration
}

func (f *fakeCopies) open(ctx context.Context, c domain.Copy, token func(context.Context) (string, error), store proxy.CopyStore) (proxy.Shadow, int64, error) {
	if ch := f.hold[string(c.Repo.Path)]; ch != nil {
		f.entered <- string(c.Repo.Path)
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, 0, ctx.Err() //nolint:wrapcheck // the test's own fake
		}
	}
	time.Sleep(f.took)
	tok, err := token(ctx)
	if err != nil {
		return nil, 0, err
	}
	if _, _, err := store.Load(ctx, 0); err != nil {
		return nil, 0, err //nolint:wrapcheck // the test's own fake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens = append(f.opens, strings.Join([]string{string(c.Repo.Path), c.Ref, string(c.Commit), string(c.PullRequests), tok}, " "))
	repo := string(c.Repo.Path)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, repo+": "+r.Method+" "+r.URL.RequestURI())
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			w.WriteHeader(http.StatusCreated)
			writeReportStatus(w, "refs/heads/fix")
			return
		}
		w.WriteHeader(http.StatusCreated)
	}), int64(len(repo)) * 1000, nil
}

func (f *fakeCopies) seen() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.opens), slices.Clone(f.calls)
}

// copyReports is what the fake portal keeps for these tests: the Moor-Copies header of each policy call, and each
// opened call, which fails when openedFails is set.
type copyReports struct {
	headers     []string
	opened      []copyCall
	openedFails bool
}

// copyRoute is the portal's routes of each copy of the task: a load or a save of the stored copy, and the report that
// the proxy opened it, which fails when openedFails is set. Any other path is not found. It is called with mu held.
func (f *fakePortal) copyRoute(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/internal/tasks/7/copies/github.com/") {
		http.NotFound(w, r)
		return
	}
	if !strings.HasSuffix(path, "/opened") {
		f.copy(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.opened = append(f.opened, copyCall{method: r.Method, path: path, body: body})
	if f.openedFails {
		http.Error(w, "the portal is down", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakePortal) copiesHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.headers)
}

func (f *fakePortal) openedCalls() []copyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.opened)
}

func (f *fakePortal) failOpened() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedFails = true
}

// copiesPolicy is a measured task on shop-web whose copies are its own repository, pinned to a pull request's head, and
// shop-web-ui, pinned to a commit with no pull request access. Its rules pass reads of both, a push to shop-web-ui,
// which its push grant gives, a gist, and reads and writes of a repository outside the list.
func copiesPolicy() wire.Policy {
	api := withCred(rule("github", "api.github.com", "GET /repos/{repo}/**", "GET /repos/{allowed}/**", "POST /graphql", "POST /repos/{repo}/**",
		"POST /gists", "GET|POST /repos/example-org/elsewhere/**"), "github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	api.GraphQLMutations = []string{"createPullRequest"}
	git := withCred(rule("git", "github.com", "GET|POST /{repo}.git/**", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack"),
		"github", wire.Inject{BasicUser: "x-access-token"})
	pol := policy(2, api, git)
	pol.Allowed = []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "github.com", Path: uiRepo}}
	pol.Pushes = []wire.PushTarget{{Host: "github.com", Path: uiRepo, DefaultBranch: "main"}}
	pol.Copies = []wire.PolicyCopy{
		{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, Ref: "refs/pull/7/head", Commit: "a1b2c3", PullRequests: "write"},
		{Repo: wire.Repo{Host: "github.com", Path: uiRepo}, Commit: "d4e5f6"},
	}
	return pol
}

// copiesRig is the forge rig under pol, with fake copies.
func copiesRig(t *testing.T, pol wire.Policy, copies *fakeCopies) *forgeRig {
	t.Helper()
	g := newForgeRig(t, func(c *proxy.Config) { c.Shadow = copies.open })
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g
}

func TestEveryPolicyCallSaysTheProxyServesCopies(t *testing.T) {
	g := copiesRig(t, copiesPolicy(), &fakeCopies{})
	if got := g.portal.copiesHeaders(); len(got) == 0 || slices.ContainsFunc(got, func(h string) bool { return h != "1" }) {
		t.Errorf("the policy calls carried %s %q, want 1 on each", wire.CopiesHeader, got)
	}
}

// A fetch and a REST read of each repository of the list, in any letter case, reach that repository's copy and not
// GitHub: shop-web-ui, whose name starts with shop-web, reaches its own. A GraphQL request reaches the own repository's.
func TestAMeasuredTasksReadsOfEachRepositoryReachThatRepositorysCopy(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	for _, u := range []string{
		"https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack",
		"https://github.com/Example-Org/Shop-Web-UI.git/info/refs?service=git-upload-pack",
		"https://api.github.com/repos/Example-Org/SHOP-WEB/pulls/3",
		"https://api.github.com/repos/example-org/shop-web-ui/contents/README.md",
		"https://api.github.com/repos/example-org/shop-web-ui",
	} {
		if code, got := g.sendTo(t, http.MethodGet, u, nil); code != http.StatusCreated {
			t.Errorf("GET %s: %d %q, want the copy's answer", u, code, got)
		}
	}
	if code, got := g.sendTo(t, http.MethodPost, "https://api.github.com/graphql", ghGraphQL(t, ghCreatePR, map[string]any{"title": "x"})); code != http.StatusCreated {
		t.Errorf("a GraphQL request: %d %q, want the copy's answer", code, got)
	}
	_, calls := copies.seen()
	want := []string{
		"example-org/shop-web: GET /github.com/example-org/shop-web.git/info/refs?service=git-upload-pack",
		"example-org/shop-web-ui: GET /github.com/Example-Org/Shop-Web-UI.git/info/refs?service=git-upload-pack",
		"example-org/shop-web: GET /api.github.com/repos/Example-Org/SHOP-WEB/pulls/3",
		"example-org/shop-web-ui: GET /api.github.com/repos/example-org/shop-web-ui/contents/README.md",
		"example-org/shop-web-ui: GET /api.github.com/repos/example-org/shop-web-ui",
		"example-org/shop-web: POST /api.github.com/graphql",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("the copies saw\n%q\nwant\n%q", calls, want)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none", n)
	}
}

func TestAPushTheRulesPassToTheSecondRepositoryReachesItsCopy(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	if code, got := g.sendTo(t, http.MethodPost, "https://github.com/"+uiRepo+".git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix"))); code != http.StatusCreated {
		t.Fatalf("a push: %d %q, want the copy's answer", code, got)
	}
	if _, calls := copies.seen(); !slices.Equal(calls, []string{uiRepo + ": POST /github.com/" + uiRepo + ".git/git-receive-pack"}) {
		t.Errorf("the copies saw %q, want the push on shop-web-ui's", calls)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none", n)
	}
}

// answer is a request's status, its X-Deny-Reason and its body.
type seenAnswer struct {
	code int
	text string
}

// realAndMeasured sends one request under the policy of a real task and under the same policy measured, and gives both
// answers and what the measured task's copies and GitHub saw.
func realAndMeasured(t *testing.T, pol wire.Policy, method, u string, body func() []byte) (seenAnswer, seenAnswer, []string, int) {
	t.Helper()
	run := pol
	run.Copies = nil
	r := copiesRig(t, run, &fakeCopies{})
	rc, rt := r.sendTo(t, method, u, body())
	copies := &fakeCopies{}
	m := copiesRig(t, pol, copies)
	mc, mt := m.sendTo(t, method, u, body())
	opens, calls := copies.seen()
	return seenAnswer{rc, rt}, seenAnswer{mc, mt}, append(opens, calls...), m.forge.calls()
}

func TestAPushWithoutThePushGrantGetsTheRefusalARealTaskGetsAndReachesNoCopy(t *testing.T) {
	pol := copiesPolicy()
	pol.Pushes = nil
	run, measured, copies, forge := realAndMeasured(t, pol, http.MethodPost, "https://github.com/"+uiRepo+".git/git-receive-pack",
		func() []byte { return receivePack(t, gitCaps, create("refs/heads/fix")) })
	if run.code != http.StatusForbidden || !strings.HasPrefix(run.text, "request_not_allowed ") {
		t.Fatalf("the real task got %+v, want request_not_allowed", run)
	}
	if measured != run {
		t.Errorf("the measured task got\n%+v\nwant the real task's\n%+v", measured, run)
	}
	if len(copies) != 0 || forge != 0 {
		t.Errorf("the copies saw %q and GitHub %d requests, want neither", copies, forge)
	}
}

func TestAMeasuredWriteTheRulesRefuseGetsTheRealRefusalWithNoTryAdvice(t *testing.T) {
	run, measured, _, forge := realAndMeasured(t, copiesPolicy(), http.MethodPatch, "https://api.github.com/repos/example-org/shop-web/issues/3",
		func() []byte { return []byte(`{"state":"closed"}`) })
	if measured != run || strings.Contains(measured.text, "do not retry it") || forge != 0 {
		t.Errorf("the measured task got\n%+v\nwant the real task's, with no Try advice,\n%+v", measured, run)
	}
}

// A write that a rule passes but that names no repository, or names one outside the list, goes to no copy and is
// refused as one the copy does not simulate. A read of that repository reaches GitHub.
func TestAPassedWriteThatGoesToNoCopyIsRefusedUnsimulated(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	for _, u := range []string{"https://api.github.com/gists", "https://api.github.com/repos/example-org/elsewhere/labels"} {
		if code, got := g.sendTo(t, http.MethodPost, u, []byte("{}")); code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
			t.Errorf("POST %s: %d %q, want shadow_unsimulated", u, code, got)
		}
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d writes, want none", n)
	}
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/elsewhere/labels", nil); code != http.StatusCreated || g.forge.calls() != 1 {
		t.Errorf("a read of elsewhere: %d %q, GitHub saw %d, want GitHub to answer it", code, got, g.forge.calls())
	}
	if opens, calls := copies.seen(); len(opens)+len(calls) != 0 {
		t.Errorf("the copies saw %q %q, want nothing", opens, calls)
	}
}

// A request whose credential the policy withholds goes to no copy: a push gets the real run's four lines without
// reaching GitHub, and a fetch goes on to GitHub with no credential, as a real task's does.
func TestARequestWhoseCredentialIsWithheldOpensNoCopyAndGetsTheRealRefusal(t *testing.T) {
	pol := copiesPolicy()
	pol.Ungranted = &wire.Ungranted{Spec: "pr-evidence", GrantedOnly: []string{"github"}, Granted: []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}}}
	copies := &fakeCopies{}
	g := copiesRig(t, pol, copies)
	code, got := g.sendTo(t, http.MethodPost, "https://github.com/"+uiRepo+".git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix")))
	want := "forge_not_granted " + domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: uiRepo}, "pr-evidence", "git push", "https://github.com/"+uiRepo+".git")
	if code != http.StatusForbidden || got != want {
		t.Errorf("a push: %d %q, want 403 with\n%s", code, got, want)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests of the push, want none", n)
	}
	if code, got := g.sendTo(t, http.MethodGet, "https://github.com/"+uiRepo+".git/info/refs?service=git-upload-pack", nil); code != http.StatusCreated || g.forge.calls() != 1 {
		t.Errorf("a fetch: %d %q, GitHub saw %d, want GitHub to answer it", code, got, g.forge.calls())
	}
	if opens, calls := copies.seen(); len(opens)+len(calls) != 0 {
		t.Errorf("the copies saw %q %q, want nothing", opens, calls)
	}
}

// Each copy opens once, at its first request, from its own entry of the list, with a token for its own repository.
func TestEachCopyOpensOnceWithItsOwnStartAccessAndToken(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	for range 2 {
		for _, u := range []string{"https://api.github.com/repos/" + uiRepo, "https://api.github.com/repos/example-org/shop-web"} {
			if code, got := g.sendTo(t, http.MethodGet, u, nil); code != http.StatusCreated {
				t.Fatalf("GET %s: %d %q", u, code, got)
			}
		}
	}
	opens, _ := copies.seen()
	want := []string{uiRepo + "  d4e5f6  read-" + uiRepo, "example-org/shop-web refs/pull/7/head a1b2c3 write " + value}
	if !slices.Equal(opens, want) {
		t.Errorf("the copies opened\n%q\nwant\n%q", opens, want)
	}
}

func TestASlowOpenOfOneCopyDoesNotHoldARequestForAnother(t *testing.T) {
	release := make(chan struct{})
	copies := &fakeCopies{hold: map[string]chan struct{}{"example-org/shop-web": release}, entered: make(chan string, 1)}
	g := copiesRig(t, copiesPolicy(), copies)
	held := make(chan int)
	go func() {
		code, _ := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/shop-web", nil)
		held <- code
	}()
	select {
	case <-copies.entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the own repository's read opened no copy")
	}
	done := make(chan int)
	go func() {
		code, _ := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/"+uiRepo, nil)
		done <- code
	}()
	select {
	case code := <-done:
		if code != http.StatusCreated {
			t.Errorf("shop-web-ui's read: %d, want its copy's answer", code)
		}
	case <-time.After(3 * time.Second):
		t.Error("shop-web-ui's read waited on shop-web's open")
	}
	close(release)
	if code := <-held; code != http.StatusCreated {
		t.Errorf("shop-web's read: %d, want its copy's answer once it opened", code)
	}
}

// After a copy opened, the portal hears of it once, with the time the open took and the copy's bytes.
func TestTheProxyReportsEachCopyItOpenedOnce(t *testing.T) {
	copies := &fakeCopies{took: 30 * time.Millisecond}
	g := copiesRig(t, copiesPolicy(), copies)
	for range 2 {
		g.sendTo(t, http.MethodGet, "https://api.github.com/repos/"+uiRepo, nil)
	}
	waitFor(t, "the opened call", func() bool { return len(g.portal.openedCalls()) == 1 })
	time.Sleep(100 * time.Millisecond)
	calls := g.portal.openedCalls()
	var in wire.CopyOpened
	if len(calls) != 1 || calls[0].path != "/internal/tasks/7/copies/github.com/example-org/shop-web-ui/opened" || json.Unmarshal(calls[0].body, &in) != nil {
		t.Fatalf("the portal got %+v, want one opened call for shop-web-ui", calls)
	}
	if in.Bytes != int64(len(uiRepo))*1000 || in.TookMS < 30 || in.TookMS > 5000 {
		t.Errorf("the opened call said %+v, want the copy's bytes and at least 30 ms", in)
	}
}

func TestAFailedOpenedCallStillAnswersTheRequest(t *testing.T) {
	copies := &fakeCopies{}
	g := copiesRig(t, copiesPolicy(), copies)
	g.portal.failOpened()
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/"+uiRepo, nil); code != http.StatusCreated {
		t.Errorf("%d %q, want the copy's answer", code, got)
	}
	waitFor(t, "the opened call", func() bool { return len(g.portal.openedCalls()) == 1 })
}

// A portal of an earlier release sends read_only and no list: the list is then the task's own repository, with pull
// request write, and no pin.
func TestReadOnlyWithNoListIsAListOfTheOwnRepository(t *testing.T) {
	pol := copiesPolicy()
	pol.Copies, pol.ReadOnly = nil, true
	copies := &fakeCopies{}
	g := copiesRig(t, pol, copies)
	if code, got := g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")); code != http.StatusCreated {
		t.Errorf("a pull request: %d %q, want the own copy's answer", code, got)
	}
	if code, got := g.sendTo(t, http.MethodPost, "https://github.com/"+uiRepo+".git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix"))); code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
		t.Errorf("a push to shop-web-ui: %d %q, want shadow_unsimulated", code, got)
	}
	if opens, _ := copies.seen(); !slices.Equal(opens, []string{"example-org/shop-web   write " + value}) {
		t.Errorf("the copies opened %q, want the own repository's alone with write", opens)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none", n)
	}
}
