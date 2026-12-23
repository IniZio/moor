package shadowforge_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// memStore is the portal's stored copy of acme/shop for one arm run, kept in memory: a save wins only on the
// version it read, keeps the first seed, and never holds less than the one before.
type memStore struct {
	mu    sync.Mutex
	saved domain.CopySaved
}

func (m *memStore) Load(_ context.Context, after int64) (domain.CopySaved, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved.Version <= after {
		return domain.CopySaved{Version: m.saved.Version}, false, nil
	}
	return m.saved, true, nil
}

func (m *memStore) Save(_ context.Context, read int64, c domain.CopySaved) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.saved.Version != read:
		return 0, &domain.CopyMovedError{Stored: m.saved.Version}
	case read > 0 && !c.Made.Covers(m.saved.Made):
		return 0, domain.ErrShadowShrinks
	}
	if m.saved.Seeded != nil {
		c.Seeded = m.saved.Seeded
	}
	c.Version = read + 1
	m.saved = c
	return c.Version, nil
}

func (m *memStore) get() domain.CopySaved {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saved
}

// bump stores the same copy again as the next version, as another proxy's save would.
func (m *memStore) bump() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved.Version++
}

// view is one proxy's way to the stored copy, which a test can make fail or hold up.
type view struct {
	*memStore
	failLoad atomic.Bool
	// onLoad and onSave run before each load and save; saveErr is what a save gives when set.
	onLoad, onSave func()
	saveErr        error
}

func (v *view) Load(ctx context.Context, after int64) (domain.CopySaved, bool, error) {
	if v.onLoad != nil {
		v.onLoad()
	}
	if v.failLoad.Load() {
		return domain.CopySaved{}, false, errors.New("the portal did not answer")
	}
	return v.memStore.Load(ctx, after)
}

func (v *view) Save(ctx context.Context, read int64, c domain.CopySaved) (int64, error) {
	if v.onSave != nil {
		v.onSave()
	}
	if v.saveErr != nil {
		return 0, v.saveErr
	}
	return v.memStore.Save(ctx, read, c)
}

// arm is one run of an arm over acme/shop: GitHub, which a test moves on by writing to its bare repository, and the
// stored copy its proxies share.
type arm struct {
	up, bare string
	store    *memStore
}

func newArm(t *testing.T) *arm {
	t.Helper()
	up, bare := forgeRepo(t, 0, func(next http.Handler) http.Handler { return next })
	// GitHub serves a commit by its id, also one no branch holds any more
	mustGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	return &arm{up: up, bare: bare, store: &memStore{}}
}

func (a *arm) view() *view { return &view{memStore: a.store} }

// newest is GitHub's API as the copy reads it to number its pull requests: n is the newest issue.
func newest(n int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/repos/acme/shop/issues" {
			_ = json.NewEncoder(w).Encode([]map[string]int{{"number": n}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	})
}

// open is a proxy's copy of acme/shop over st, and its clone URL. GitHub's newest issue is 41 unless seed says other.
func (a *arm) open(t *testing.T, st shadowforge.Store, seed ...func(*shadowforge.Seed)) (*shadowforge.Shadow, string, error) {
	t.Helper()
	api := httptest.NewServer(newest(41))
	t.Cleanup(api.Close)
	s := shadowforge.Seed{
		Dir: t.TempDir(), Repo: "acme/shop", Git: strings.TrimSuffix(a.up, "/acme/shop.git"), API: api.URL,
		Page: "https://moor.example/tasks/7/shadow", Token: func(context.Context) (string, error) { return token, nil }, Store: st,
	}
	for _, f := range seed {
		f(&s)
	}
	sh, err := shadowforge.Open(t.Context(), s)
	if err != nil {
		return nil, "", fmt.Errorf("open: %w", err)
	}
	srv := httptest.NewServer(sh)
	t.Cleanup(srv.Close)
	return sh, srv.URL + "/github.com/acme/shop.git", nil
}

func (a *arm) mustOpen(t *testing.T, st shadowforge.Store, seed ...func(*shadowforge.Seed)) (*shadowforge.Shadow, string) {
	t.Helper()
	sh, url, err := a.open(t, st, seed...)
	if err != nil {
		t.Fatal(err)
	}
	return sh, url
}

// move is GitHub moving on after the arm's first use: a new commit on main, a new branch and tag, and feature deleted.
func (a *arm) move(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	mustGit(t, dir, "clone", "-q", a.bare, ".")
	mustGit(t, dir, "commit", "-q", "--allow-empty", "-m", "later")
	mustGit(t, dir, "tag", "v2")
	mustGit(t, dir, "push", "-q", "origin", "main", "v2", "main:refs/heads/late", ":feature")
}

// tag tags main on GitHub.
func (a *arm) tag(t *testing.T, name string) {
	t.Helper()
	mustGit(t, a.bare, "tag", name, "main")
}

// refs is every ref the copy at url serves, by name, at its commit, HEAD left out.
func refs(t *testing.T, url string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, line := range strings.Split(mustGit(t, t.TempDir(), "ls-remote", url), "\n") {
		sha, ref, ok := strings.Cut(line, "\t")
		if ok && ref != "HEAD" {
			out[ref] = sha
		}
	}
	return out
}

// seedRefs is the stored seed's refs as plain strings.
func seedRefs(c domain.CopySaved) map[string]string {
	out := map[string]string{}
	if c.Seeded != nil {
		for ref, sha := range c.Seeded.Refs {
			out[ref] = string(sha)
		}
	}
	return out
}

// barrier holds the first call of each of n callers until all n arrive, or 10 seconds pass.
func barrier(n int) func() func() {
	var wg sync.WaitGroup
	wg.Add(n)
	all := make(chan struct{})
	go func() { wg.Wait(); close(all) }()
	return func() func() {
		var once sync.Once
		return func() {
			once.Do(func() {
				wg.Done()
				select {
				case <-all:
				case <-time.After(10 * time.Second):
				}
			})
		}
	}
}

func openPull(sh *shadowforge.Shadow, title string) *httptest.ResponseRecorder {
	return call(sh, http.MethodPost, "/repos/acme/shop/pulls", fmt.Sprintf(`{"title":%q,"head":"try/fix","base":"main"}`, title))
}

func pullTitle(t *testing.T, sh *shadowforge.Shadow, n int) string {
	t.Helper()
	rec := call(sh, http.MethodGet, fmt.Sprintf("/repos/acme/shop/pulls/%d", n), "")
	if rec.Code != http.StatusOK {
		return ""
	}
	var p struct{ Title string }
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	return p.Title
}

func pushFix(t *testing.T, url string) string {
	t.Helper()
	dir, commit := work(t, try{shadow: url}, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")
	return commit
}

// Two proxies open the arm's copy at once, with GitHub moving on between their clones. One picture wins, and both
// copies and the store hold it.
func TestTwoCopiesOpeningAtOnceEndWithOneSeed(t *testing.T) {
	a := newArm(t)
	va, vb := a.view(), a.view()
	moved, opened := make(chan struct{}), make(chan struct{})
	var once sync.Once
	va.onLoad = func() { once.Do(func() { a.move(t); close(moved) }) }
	hold := barrier(2)
	va.onSave, vb.onSave = hold(), hold()
	var urls [2]string
	var errs [2]error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer close(opened)
		_, urls[0], errs[0] = a.open(t, va)
	}()
	go func() {
		defer wg.Done()
		select {
		case <-moved:
		case <-opened:
			once.Do(func() { a.move(t); close(moved) })
		}
		_, urls[1], errs[1] = a.open(t, vb)
	}()
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("open: %v, %v", errs[0], errs[1])
	}
	stored := seedRefs(a.store.get())
	if len(stored) == 0 {
		t.Fatalf("the store holds no seed: %+v", a.store.get())
	}
	for i, url := range urls {
		if got := refs(t, url); !maps.Equal(got, stored) {
			t.Errorf("copy %d serves %v, want the stored seed %v", i, got, stored)
		}
	}
}

// A proxy that clones after GitHub moved on shows the arm's branches and tags, and what the arm pushed, and none of
// GitHub's later refs.
func TestASecondCopyShowsTheArmsBranchesAndTagsOnly(t *testing.T) {
	a := newArm(t)
	a.tag(t, "v1")
	_, ua := a.mustOpen(t, a.view())
	fix := pushFix(t, ua)
	want := refs(t, ua)
	a.move(t)
	_, ub := a.mustOpen(t, a.view())
	got := refs(t, ub)
	if !maps.Equal(got, want) {
		t.Errorf("the second copy serves %v, want the arm's %v", got, want)
	}
	if got["refs/tags/v1"] == "" || got["refs/tags/v2"] != "" || got["refs/heads/late"] != "" || got["refs/heads/feature"] == "" {
		t.Errorf("the second copy has v1 %q, v2 %q, late %q, feature %q: want the arm's tags and branches only",
			got["refs/tags/v1"], got["refs/tags/v2"], got["refs/heads/late"], got["refs/heads/feature"])
	}
	back := filepath.Join(t.TempDir(), "back")
	mustGit(t, ".", "clone", "-q", "--branch", "try/fix", ub, back)
	if c := mustGit(t, back, "rev-parse", "HEAD"); c != fix {
		t.Errorf("try/fix from the second copy is at %s, want %s", c, fix)
	}
}

// A ref the Try pinned starts at its commit, in the copy and in the stored seed.
func TestAPinnedRefStartsAtItsCommit(t *testing.T) {
	a := newArm(t)
	old := head(t, a.up, "refs/heads/main")
	a.move(t)
	_, url := a.mustOpen(t, a.view(), func(s *shadowforge.Seed) { s.Ref, s.Commit = "refs/heads/main", old })
	if got := refs(t, url)["refs/heads/main"]; got != old {
		t.Errorf("the copy has main at %s, want the pinned %s", got, old)
	}
	if got := seedRefs(a.store.get())["refs/heads/main"]; got != old {
		t.Errorf("the stored seed has main at %s, want the pinned %s", got, old)
	}
}

// Two proxies open a pull request at once. Each gets its own number, counted on from the seed's newest issue, and the
// loser's first try is gone from both copies and the store.
func TestTwoPullRequestsOpenedAtOnceGetTwoNumbers(t *testing.T) {
	a := newArm(t)
	va, vb := a.view(), a.view()
	sa, ua := a.mustOpen(t, va)
	pushFix(t, ua)
	// GitHub gained issues by the time the second proxy opens: its numbers still count on from the seed's 41
	sb, ub := a.mustOpen(t, vb, func(s *shadowforge.Seed) {
		api := httptest.NewServer(newest(50))
		t.Cleanup(api.Close)
		s.API = api.URL
	})
	hold := barrier(2)
	va.onSave, vb.onSave = hold(), hold()
	titles := pullsAtOnce(t, sa, sb)
	if len(titles) != 2 || titles[42] == "" || titles[43] == "" {
		t.Fatalf("the pull requests got numbers %v, want 42 and 43", titles)
	}
	stored := map[int]string{}
	for _, p := range a.store.get().Made.Pulls {
		stored[p.Number] = p.Title
	}
	if !maps.Equal(stored, titles) {
		t.Errorf("the store holds %v, want %v", stored, titles)
	}
	holdsPulls(t, sa, ua, titles)
	holdsPulls(t, sb, ub, titles)
}

// pullsAtOnce opens a pull request on each copy at once, and gives each one's title by the number it got.
func pullsAtOnce(t *testing.T, copies ...*shadowforge.Shadow) map[int]string {
	t.Helper()
	recs := make([]*httptest.ResponseRecorder, len(copies))
	var wg sync.WaitGroup
	for i, sh := range copies {
		wg.Add(1)
		go func() { defer wg.Done(); recs[i] = openPull(sh, fmt.Sprintf("from %c", 'A'+i)) }()
	}
	wg.Wait()
	titles := map[int]string{}
	for i, rec := range recs {
		var p struct{ Number int }
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
			t.Fatalf("pull request %c: %d %s", 'A'+i, rec.Code, rec.Body)
		}
		titles[p.Number] = fmt.Sprintf("from %c", 'A'+i)
	}
	return titles
}

// holdsPulls checks that the copy sh, served at url, has exactly the pull requests titles names, and their refs.
func holdsPulls(t *testing.T, sh *shadowforge.Shadow, url string, titles map[int]string) {
	t.Helper()
	for n, title := range titles {
		if got := pullTitle(t, sh, n); got != title {
			t.Errorf("%s has pull request %d titled %q, want %q", url, n, got, title)
		}
	}
	var pulls []string
	for ref := range refs(t, url) {
		if strings.HasPrefix(ref, "refs/pull/") && ref != pullHead {
			pulls = append(pulls, ref)
		}
	}
	if len(pulls) != len(titles) {
		t.Errorf("%s serves the pull request refs %v, want those of %v only", url, pulls, titles)
	}
}

// A pull request whose save failed, or lost three times, is gone from the copy once it loads again.
func TestAPullRequestThatFailedToSaveIsGone(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(a *arm, v *view)
	}{
		{"the store fails", func(_ *arm, v *view) { v.saveErr = errors.New("the portal did not answer") }},
		{"another proxy saves first each time", func(a *arm, v *view) { v.onSave = a.store.bump }},
	} {
		t.Run(c.name, func(t *testing.T) { pullFailsToSave(t, c.fail) })
	}
}

func pullFailsToSave(t *testing.T, fail func(a *arm, v *view)) {
	t.Helper()
	a := newArm(t)
	v := a.view()
	sh, url := a.mustOpen(t, v)
	pushFix(t, url)
	fail(a, v)
	if rec := openPull(sh, "lost"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a pull request whose save failed: %d %s, want 503", rec.Code, rec.Body)
	}
	v.saveErr, v.onSave = nil, nil
	if got := pullTitle(t, sh, 42); got != "" {
		t.Errorf("the copy still has pull request 42 %q", got)
	}
	if _, ok := refs(t, url)["refs/pull/42/head"]; ok {
		t.Error("the copy still serves refs/pull/42/head")
	}
	if m, err := sh.Made(t.Context()); err != nil || len(m.Pulls) != 0 {
		t.Errorf("the copy made %+v %v, want no pull request", m.Pulls, err)
	}
	if p := a.store.get().Made.Pulls; len(p) != 0 {
		t.Errorf("the store holds %+v", p)
	}
}

// A push the size limit refuses in the first copy is refused in a copy that cloned after GitHub gained 3 MiB, too:
// the limit measures against the arm's seed, as the bundle does.
func TestAPushOverTheLimitIsRefusedByACopyThatClonedLater(t *testing.T) {
	a := newArm(t)
	limit := func(s *shadowforge.Seed) { s.MaxBundle = 1 << 20 }
	a.mustOpen(t, a.view(), limit)
	dir := t.TempDir()
	mustGit(t, dir, "clone", "-q", a.bare, ".")
	commitFile(t, dir, "heavy.bin", randomBytes(t, 3<<20))
	mustGit(t, dir, "push", "-q", "origin", "main")
	_, ub := a.mustOpen(t, a.view(), limit)

	box := filepath.Join(t.TempDir(), "box")
	mustGit(t, ".", "clone", "-q", a.up, box)
	mustGit(t, box, "switch", "-q", "-c", "try/big")
	if err := os.WriteFile(filepath.Join(box, "fix.txt"), []byte("fix"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, box, "add", "fix.txt")
	mustGit(t, box, "commit", "-q", "-m", "fix")
	mustGit(t, box, "remote", "set-url", "origin", ub)
	unchunked := []string{"-c", "http.postBuffer=16777216"}
	out, err := git(t, box, append(unchunked, "push", "-q", "origin", "try/big")...)
	if err == nil || !strings.Contains(out, "keeps at most 1 MiB") {
		t.Errorf("a push 3 MiB past the arm's seed: %v %s, want it refused at 1 MiB", err, out)
	}
	if got := refs(t, ub)["refs/heads/try/big"]; got != "" {
		t.Errorf("the copy took try/big at %s", got)
	}
}

// A copy that cannot load the stored copy answers no request from what it held before, and answers again from the
// newer copy once the store does.
func TestACopyWhoseStoreFailsToLoadAnswersNothingStale(t *testing.T) {
	a := newArm(t)
	sa, ua := a.mustOpen(t, a.view())
	vb := a.view()
	sb, ub := a.mustOpen(t, vb)
	vb.failLoad.Store(true)
	fix := pushFix(t, ua)
	if rec := openPull(sa, "from A"); rec.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/github.com/acme/shop.git/info/refs?service=git-upload-pack", "/api.github.com/repos/acme/shop/pulls/42"} {
		rec := httptest.NewRecorder()
		sb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusBadGateway {
			t.Errorf("%s with the store down: %d %s, want 502", path, rec.Code, rec.Body)
		}
	}
	vb.failLoad.Store(false)
	if got := refs(t, ub)["refs/heads/try/fix"]; got != fix {
		t.Errorf("the copy serves try/fix at %q once the store answers, want %s", got, fix)
	}
	if got := pullTitle(t, sb, 42); got != "from A" {
		t.Errorf("the copy has pull request 42 %q once the store answers, want the other proxy's", got)
	}
}
