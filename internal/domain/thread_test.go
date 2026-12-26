package domain

import "testing"

func TestAForkPullRequestWhoseAuthorCannotWriteChecksOutTheDefaultBranch(t *testing.T) {
	head := PullHead{Ref: "refs/pull/90/head", Commit: "5f0e2b"}
	cases := []struct {
		name     string
		fork     bool
		writes   bool
		wantHead bool
	}{
		{"the repository's own branch", false, false, true},
		{"a fork by a writer", true, true, true},
		{"a fork by someone who cannot write", true, false, false},
	}
	for _, c := range cases {
		h := head
		h.Fork, h.AuthorWrites = c.fork, c.writes
		ref, commit := h.Checkout()
		if got := ref == head.Ref && commit == head.Commit; got != c.wantHead || (!c.wantHead && (ref != "" || commit != "")) {
			t.Errorf("%s: checks out %q at %q, want the head %v", c.name, ref, commit, c.wantHead)
		}
	}
}

func TestPullRequestsAndIssuesShareOneThreadKeyPerNumber(t *testing.T) {
	repo := Repo{Host: "github.com", Path: "Example-Org/Shop-Web"}
	if got, want := (Comment{Repo: repo, Number: 12}).ThreadKey("github"), (ThreadKey{Surface: "github", Ref: "github.com/example-org/shop-web#12"}); got != want {
		t.Errorf("ThreadKey = %+v, want %+v", got, want)
	}
	if (Comment{Repo: repo, Number: 12, OnIssue: true}).ThreadKey("github") != (Comment{Repo: repo, Number: 12}).ThreadKey("github") {
		t.Error("a comment on issue 12 and one on pull request 12 name different threads")
	}
}
