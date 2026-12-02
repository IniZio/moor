package github_test

import (
	"context"
	"testing"
)

func TestIssueClosedReadsTheIssueStateAlsoWhereTheAppIsNotInstalled(t *testing.T) {
	r := newRig(t)
	r.fake.SetIssue("example-org/shop-web", 7, "closed")
	r.fake.SetIssue("example-org/shop-web", 8, "open")
	r.fake.SetIssue("other-org/tools", 3, "closed")
	r.fake.Uninstall("other-org")
	ctx := context.Background()
	for _, c := range []struct {
		repo string
		n    int
		want bool
	}{{"example-org/shop-web", 7, true}, {"example-org/shop-web", 8, false}, {"other-org/tools", 3, true}} {
		if got, err := r.adapter.IssueClosed(ctx, c.repo, c.n); err != nil || got != c.want {
			t.Errorf("%s#%d closed %v, %v; want %v", c.repo, c.n, got, err, c.want)
		}
	}
	if _, err := r.adapter.IssueClosed(ctx, "example-org/shop-web", 9); err == nil {
		t.Error("an issue that is not there read as open")
	}
}
