package shadowforge_test

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// box is a clone of the copy at url, as git in a Box has it.
func box(t *testing.T, url string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "box")
	mustGit(t, ".", "clone", "-q", url, dir)
	return dir
}

// pushAtOnce pushes branch from each of dirs at once, and gives each push's output and error.
func pushAtOnce(t *testing.T, branches []string, dirs ...string) ([]string, []error) {
	t.Helper()
	outs, errs := make([]string, len(dirs)), make([]error, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Add(1)
		go func() { defer wg.Done(); outs[i], errs[i] = git(t, dir, "push", "origin", branches[i]) }()
	}
	wg.Wait()
	return outs, errs
}

// storedBranch is the commit of branch in what the store holds the arm made, empty when it holds none.
func storedBranch(c domain.CopySaved, branch string) string {
	for _, b := range c.Made.Branches {
		if b.Name == branch {
			return b.SHA
		}
	}
	return ""
}

// Two proxies take a push to one branch at once, 20 times. Each time one push lands and the other gets git's own
// answer to a tie; its client fetches, rebases and pushes again, and both commits land.
func TestTiedPushesToOneBranchBothLandAfterARebase(t *testing.T) {
	a := newArm(t)
	va, vb := a.view(), a.view()
	_, ua := a.mustOpen(t, va)
	_, ub := a.mustOpen(t, vb)
	ca, cb := box(t, ua), box(t, ub)
	mustGit(t, ca, "switch", "-q", "-c", "try/fix")
	commitFile(t, ca, "a0.txt", "a0")
	mustGit(t, ca, "push", "-q", "origin", "try/fix")
	mustGit(t, cb, "fetch", "-q", "origin")
	mustGit(t, cb, "switch", "-q", "try/fix")
	want := []string{"a0.txt"}
	for i := 1; i <= 20; i++ {
		commitFile(t, ca, "a"+strconv.Itoa(i)+".txt", "a")
		commitFile(t, cb, "b"+strconv.Itoa(i)+".txt", "b")
		want = append(want, "a"+strconv.Itoa(i)+".txt", "b"+strconv.Itoa(i)+".txt")
		tie(t, i, va, vb, ca, cb)
	}
	tip := refs(t, ua)["refs/heads/try/fix"]
	if got := refs(t, ub)["refs/heads/try/fix"]; got != tip {
		t.Errorf("the proxies end with try/fix at %s and %s", tip, got)
	}
	if got := storedBranch(a.store.get(), "try/fix"); got != tip {
		t.Errorf("the store holds try/fix at %s, the proxies at %s", got, tip)
	}
	files := strings.Fields(mustGit(t, ca, "ls-tree", "--name-only", tip))
	for _, f := range want {
		if !strings.Contains(" "+strings.Join(files, " ")+" ", " "+f+" ") {
			t.Errorf("try/fix at %s lacks %s: %v", tip, f, files)
		}
	}
}

// tie pushes try/fix from the boxes ca and cb at once, through the proxies of va and vb. One push must be refused
// with git's answer to a tie; its box fetches, rebases and pushes again, and the other box catches up.
func tie(t *testing.T, i int, va, vb *view, ca, cb string) {
	t.Helper()
	hold := barrier(2)
	va.onSave, vb.onSave = hold(), hold()
	outs, errs := pushAtOnce(t, []string{"try/fix", "try/fix"}, ca, cb)
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("tie %d: pushes gave %v and %v, want one refused:\n%s\n%s", i, errs[0], errs[1], outs[0], outs[1])
	}
	lost, won, out := cb, ca, outs[1]
	if errs[0] != nil {
		lost, won, out = ca, cb, outs[0]
	}
	if !strings.Contains(out, "cannot lock ref 'refs/heads/try/fix'") {
		t.Fatalf("tie %d: the refused push said %s, want git's cannot lock ref", i, out)
	}
	mustGit(t, lost, "fetch", "-q", "origin")
	mustGit(t, lost, "rebase", "-q", "origin/try/fix")
	if out, err := git(t, lost, "push", "origin", "try/fix"); err != nil {
		t.Fatalf("tie %d: the push after a rebase: %v %s", i, err, out)
	}
	mustGit(t, won, "fetch", "-q", "origin")
	mustGit(t, won, "rebase", "-q", "origin/try/fix")
}

// A push to another branch, whose save loses to a push on try/fix, lands with no second try by its client.
func TestAPushToAnotherBranchDuringATieLands(t *testing.T) {
	a := newArm(t)
	va, vb := a.view(), a.view()
	_, ua := a.mustOpen(t, va)
	_, ub := a.mustOpen(t, vb)
	ca, cb := box(t, ua), box(t, ub)
	mustGit(t, ca, "switch", "-q", "-c", "try/fix")
	commitFile(t, ca, "fix.txt", "fix")
	mustGit(t, cb, "switch", "-q", "-c", "try/other")
	commitFile(t, cb, "other.txt", "other")
	hold := barrier(2)
	va.onSave, vb.onSave = hold(), hold()
	outs, errs := pushAtOnce(t, []string{"try/fix", "try/other"}, ca, cb)
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("pushes: %v %s; %v %s", errs[0], outs[0], errs[1], outs[1])
	}
	fix, other := mustGit(t, ca, "rev-parse", "HEAD"), mustGit(t, cb, "rev-parse", "HEAD")
	stored := a.store.get()
	if storedBranch(stored, "try/fix") != fix || storedBranch(stored, "try/other") != other {
		t.Errorf("the store holds %+v, want try/fix %s and try/other %s", stored.Made.Branches, fix, other)
	}
	for _, url := range []string{ua, ub} {
		got := refs(t, url)
		if got["refs/heads/try/fix"] != fix || got["refs/heads/try/other"] != other {
			t.Errorf("%s serves try/fix %q and try/other %q, want %s and %s", url, got["refs/heads/try/fix"], got["refs/heads/try/other"], fix, other)
		}
	}
}

// A push whose save fails for a reason other than a newer copy is refused in git's words, and the clone is back at
// the stored copy.
func TestAPushWhoseSaveFailsIsRefused(t *testing.T) {
	a := newArm(t)
	v := a.view()
	_, url := a.mustOpen(t, v)
	before := refs(t, url)
	v.saveErr = errors.New("the portal did not answer")
	dir := box(t, url)
	mustGit(t, dir, "switch", "-q", "-c", "try/fix")
	commitFile(t, dir, "fix.txt", "fix")
	out, err := git(t, dir, "push", "origin", "try/fix")
	if err == nil || !strings.Contains(out, "the Try's copy could not be saved") {
		t.Errorf("a push whose save failed: %v %s, want it refused as not saved", err, out)
	}
	v.saveErr = nil
	if got := refs(t, url); !maps.Equal(got, before) {
		t.Errorf("the copy serves %v after the failed save, want the stored %v", got, before)
	}
}

// A proxy that is gone before it saves a push gave its client no ok, and the store holds nothing of the push.
func TestAPushWhoseProxyIsGoneBeforeItsSaveIsLost(t *testing.T) {
	a := newArm(t)
	v := a.view()
	sh, _ := a.mustOpen(t, v)
	srv := httptest.NewServer(sh)
	t.Cleanup(srv.Close)
	url := srv.URL + "/github.com/acme/shop.git"
	dir := box(t, url)
	mustGit(t, dir, "switch", "-q", "-c", "try/fix")
	commitFile(t, dir, "fix.txt", "fix")
	// the proxy's container is removed: its connections end, and its save never reaches the store
	v.onSave = srv.CloseClientConnections
	v.saveErr = errors.New("the proxy's container was removed")
	out, err := git(t, dir, "push", "origin", "try/fix")
	if err == nil || strings.Contains(out, "try/fix -> try/fix") {
		t.Errorf("a push whose proxy died before its save: %v %s, want no ok", err, out)
	}
	if b := a.store.get().Made.Branches; len(b) != 0 {
		t.Errorf("the store holds %+v", b)
	}
	_, ub := a.mustOpen(t, a.view())
	if got, want := refs(t, ub), seedRefs(a.store.get()); !maps.Equal(got, want) {
		t.Errorf("a new copy serves %v, want the stored %v", got, want)
	}
}

// A push of 3 MiB lands with git's own settings, which send it in pieces, and one past the limit is refused in the
// limit's words.
func TestALargePushReachesGit(t *testing.T) {
	for _, c := range []struct {
		name  string
		limit int64
		lands bool
	}{
		{"under the limit", 0, true},
		{"past the limit", 2 << 20, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newArm(t)
			_, url := a.mustOpen(t, a.view(), func(s *shadowforge.Seed) { s.MaxBundle = c.limit })
			dir := box(t, url)
			mustGit(t, dir, "switch", "-q", "-c", "try/big")
			commitFile(t, dir, "big.bin", randomBytes(t, 3<<20))
			out, err := git(t, dir, "push", "origin", "try/big")
			switch {
			case c.lands && err != nil:
				t.Errorf("a 3 MiB push: %v %s", err, out)
			case !c.lands && (err == nil || !strings.Contains(out, "keeps at most 2 MiB")):
				t.Errorf("a 3 MiB push past a 2 MiB limit: %v %s, want the limit's reason", err, out)
			}
			if got := refs(t, url)["refs/heads/try/big"] != ""; got != c.lands {
				t.Errorf("the copy has try/big: %v, want %v", got, c.lands)
			}
		})
	}
}

// answers serves h and keeps the status and deny reason of each push it answered.
type answers struct {
	h    http.Handler
	mu   sync.Mutex
	code int
	deny string
	body string
}

func (a *answers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
		a.h.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, r)
	a.mu.Lock()
	a.code, a.deny, a.body = rec.Code, rec.Header().Get("X-Deny-Reason"), rec.Body.String()
	a.mu.Unlock()
	maps.Copy(w.Header(), rec.Header())
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// A push that never ends ends at the copy's bound: git and every process it started are gone, the clone is back at
// the stored copy, and the client gets 504 with the reason.
func TestAPushThatNeverEndsEndsAtTheBound(t *testing.T) {
	a := newArm(t)
	var dir string
	sh, _ := a.mustOpen(t, a.view(), func(s *shadowforge.Seed) { dir, s.PushTime = s.Dir, 2*time.Second })
	pgid := filepath.Join(t.TempDir(), "pgid")
	hook := "#!/bin/sh\nawk '{print $5}' /proc/$$/stat > " + pgid + "\nsleep 600\n"
	if err := os.WriteFile(filepath.Join(dir, "shadow.git", "hooks", "pre-receive"), []byte(hook), 0o700); err != nil { //nolint:gosec // a hook must be executable
		t.Fatal(err)
	}
	ans := &answers{h: sh}
	srv := httptest.NewServer(ans)
	t.Cleanup(srv.Close)
	url := srv.URL + "/github.com/acme/shop.git"
	before := refs(t, url)
	box := box(t, url)
	mustGit(t, box, "switch", "-q", "-c", "try/fix")
	commitFile(t, box, "fix.txt", "fix")
	start := time.Now()
	out, err := git(t, box, "push", "origin", "try/fix")
	if took := time.Since(start); err == nil || took > 30*time.Second {
		t.Errorf("a push whose hook never ends: %v after %s: %s", err, took, out)
	}
	ans.mu.Lock()
	code, deny, body := ans.code, ans.deny, ans.body
	ans.mu.Unlock()
	if code != http.StatusGatewayTimeout || deny != string(domain.DenyShadowSlow) || !strings.Contains(body, "2s") {
		t.Errorf("the push was answered %d %q %q, want 504 %s naming the bound", code, deny, body, domain.DenyShadowSlow)
	}
	raw, err := os.ReadFile(pgid)
	if err != nil {
		t.Fatalf("the hook never ran: %v", err)
	}
	group, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(-group, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("process group %d of the push is still there: %v", group, err)
	}
	if got := refs(t, url); !maps.Equal(got, before) {
		t.Errorf("the copy serves %v after the push ended, want the stored %v", got, before)
	}
}

// A branch the arm wrote stays in what it made when a push puts it back on its first commit.
func TestABranchPushedBackToItsFirstCommitStaysMade(t *testing.T) {
	a := newArm(t)
	sh, url := a.mustOpen(t, a.view())
	first := refs(t, url)["refs/heads/feature"]
	dir := box(t, url)
	mustGit(t, dir, "switch", "-q", "feature")
	commitFile(t, dir, "more.txt", "more")
	mustGit(t, dir, "push", "-q", "origin", "feature")
	// the push brings try/other's new commit too: git 2.49 never ends a push that brings no new object
	mustGit(t, dir, "switch", "-q", "-c", "try/other")
	commitFile(t, dir, "other.txt", "other")
	mustGit(t, dir, "push", "-q", "-f", "origin", first+":refs/heads/feature", "try/other")
	if got := storedBranch(a.store.get(), "feature"); got != first {
		t.Errorf("the store holds feature at %q, want it made at its first commit %s", got, first)
	}
	m, err := sh.Made(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(m.Branches), "feature") {
		t.Errorf("the copy made %+v, want feature among them", m.Branches)
	}
	later, _ := a.mustOpen(t, a.view())
	if m, err := later.Made(t.Context()); err != nil || !strings.Contains(fmt.Sprint(m.Branches), "feature") {
		t.Errorf("a later copy made %+v %v, want feature among them", m.Branches, err)
	}
}
