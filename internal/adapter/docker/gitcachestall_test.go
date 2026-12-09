package docker

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// stall holds a request open without a byte until its client goes, while stalls is above zero, and counts it.
func (f *mirrorForge) stall(r *http.Request) bool {
	if f.stalls.Add(-1) < 0 {
		f.stalls.Add(1)
		return false
	}
	f.stalled.Add(1)
	<-r.Context().Done()
	return true
}

// stalling serves next unless the forge stalls the request.
func (f *mirrorForge) stalling(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.stall(r) {
			next(w, r)
		}
	})
}

// stallWait bounds each fill in these tests, so a fill that nothing stops fails the test instead of hanging it.
const stallWait = time.Minute

func timedFill(d *Docker, f *mirrorForge, task domain.TaskID, lim domain.GitCacheLimits, wait time.Duration) (domain.GitCacheUse, time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), stallWait)
	defer cancel()
	began := time.Now()
	use, err := d.FillGitCache(ctx, GitFill{Key: Key{Task: task, Run: 1, Gen: 1}, Repo: mirrorRepo, URL: f.url, Limits: lim, Wait: wait})
	if err != nil {
		use = domain.NewGitCacheNotUsed("the request was refused: " + err.Error())
	}
	return use, time.Since(began)
}

func wantStopped(t *testing.T, what string, use domain.GitCacheUse, took, bound time.Duration) {
	t.Helper()
	if use.State() != domain.GitCacheNotUsed || !strings.Contains(use.Reason(), "was stopped after") || took > bound+15*time.Second {
		t.Fatalf("%s gave %s %q after %s, want not used, stopped at its bound of %s", what, use.State(), use.Reason(), took.Round(time.Second), bound)
	}
	t.Log(use.Line())
}

func TestARefreshFromAForgeThatSendsNothingStopsAtItsBoundAndLeavesNoFinishedMirror(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gcs1")
	lim := domain.GitCacheLimits{FillBound: stallWait}
	first := fill(d, f, "gcs1", lim)
	wantState(t, first, domain.GitCacheFilled)
	f.push(t, 1)
	f.stalls.Store(1)
	use, took := timedFill(d, f, "gcs1", lim, 0)
	wantStopped(t, "a refresh from a forge that sends nothing", use, took, lim.FillLimit(first.Facts().FillSeconds))
	if got, err := inMirror(t, d, false, "ls moor-mirror*"); err != nil || got != "moor-mirror.prev" {
		t.Fatalf("a stopped refresh left %q, %v, want the state file moved aside", got, err)
	}
	again := fill(d, f, "gcs1", domain.GitCacheLimits{})
	wantState(t, again, domain.GitCacheRefreshed)
	if again.Facts().FirstFillSeconds != first.Facts().FillSeconds {
		t.Errorf("the refresh after the stop says the first fill took %.3f s, it took %.3f s", again.Facts().FirstFillSeconds, first.Facts().FillSeconds)
	}
}

func TestAFirstFillFromAForgeThatSendsNothingEndsAtGitsStallLimit(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gcs2")
	f.stalls.Store(1)
	use, took := timedFill(d, f, "gcs2", domain.GitCacheLimits{FillStall: time.Second}, 0)
	if use.State() != domain.GitCacheNotUsed || !strings.Contains(use.Reason(), "too slow") || took > 20*time.Second {
		t.Fatalf("a first fill from a forge that sends nothing gave %s %q after %s, want not used with git's stall reason", use.State(), use.Reason(), took.Round(time.Second))
	}
	if got, err := inMirror(t, d, false, "ls moor-mirror* 2>/dev/null; true"); err != nil || got != "" {
		t.Fatalf("a first fill that stalled left %q, %v, want no state file", got, err)
	}
}

func TestAStartWaitingBehindAStalledFillGoesOnOnceTheHolderIsStopped(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gcs3", "gcs4")
	lim := domain.GitCacheLimits{FillBound: 5 * time.Second}
	f.stalls.Store(1)
	held := make(chan domain.GitCacheUse, 1)
	var heldFor time.Duration
	go func() {
		u, took := timedFill(d, f, "gcs3", lim, 0)
		heldFor = took
		held <- u
	}()
	waitFor(t, "the holder's fetch to reach the forge", func() bool { return f.stalled.Load() > 0 })
	use, took := timedFill(d, f, "gcs4", lim, stallWait)
	wantState(t, use, domain.GitCacheFilled)
	if took > lim.FillBound+15*time.Second {
		t.Errorf("the waiting start filled after %s, want within the holder's bound of %s", took.Round(time.Second), lim.FillBound)
	}
	wantStopped(t, "the stalled holder", <-held, heldFor, lim.FillBound)
}
