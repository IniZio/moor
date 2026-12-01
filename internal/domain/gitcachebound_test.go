package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheByteBoundJudgesOnlyACheckoutOfTheTipTheFillRecorded(t *testing.T) {
	lim := domain.GitCacheLimits{CheckoutBound: 10_000_000, FreeFloor: 1}
	tip := string(mirrorFacts.Tip)
	for _, c := range []struct {
		name        string
		use         domain.GitCacheUse
		ref, commit string
		bound       int64
	}{
		{"default branch of a fresh mirror", domain.NewGitCacheHit(mirrorFacts), "", "", lim.CheckoutBound},
		{"the recorded tip by its commit", domain.NewGitCacheRefreshed(mirrorFacts), "", tip, lim.CheckoutBound},
		{"the recorded tip by a short commit", domain.NewGitCacheFilled(mirrorFacts), "", tip[:12], lim.CheckoutBound},
		{"a pull request head", domain.NewGitCacheHit(mirrorFacts), "refs/pull/7/head", "c0ffee1234567", 0},
		{"another commit", domain.NewGitCacheHit(mirrorFacts), "", "c0ffee1234567", 0},
		{"a mirror left as it stands for lack of disk", domain.NewGitCacheSkipped(1, true), "", "", 0},
		{"no mirror", domain.NewGitCacheNotUsed("x"), "", "", 0},
	} {
		got := c.use.CheckoutLimits(c.ref, c.commit, lim)
		if got.CheckoutBound != c.bound || got.FreeFloor != lim.FreeFloor {
			t.Errorf("%s: the checkout is judged by %+v, want a bound of %d and the rest kept", c.name, got, c.bound)
		}
	}
}

func TestAPullRequestCheckoutThatFetchesItsOwnObjectsKeepsTheMirrorAndOneOfTheTipDoesNot(t *testing.T) {
	lim := domain.GitCacheLimits{CheckoutBound: 10_000_000}
	use := domain.NewGitCacheHit(mirrorFacts)
	big := domain.MirrorCheckout{FetchedBytes: 50_000_000}
	if got := use.Checked(big, use.CheckoutLimits("refs/pull/7/head", "c0ffee1234567", lim)); got.State() != domain.GitCacheHit {
		t.Errorf("a pull request checkout that fetched 50 MB reads as %s: %s", got.State(), got.Reason())
	}
	if got := use.Checked(big, use.CheckoutLimits("", "", lim)); got.State() != domain.GitCacheBroken {
		t.Errorf("a checkout of the recorded tip that fetched 50 MB reads as %s, want broken", got.State())
	}
}
