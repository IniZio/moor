package github_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
)

func shopRepos(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("example-org/shop-%03d", i)
	}
	return out
}

func TestRepositoriesListsEveryActiveInstallationToTheEnd(t *testing.T) {
	r := newRig(t)
	big := shopRepos(150)
	big[0] = "Example-Org/Shop-000"
	r.fake.AddInstallation("example-org", false, big...)
	r.fake.AddInstallation("other-org", true, "other-org/hidden")
	r.fake.AddInstallation("third-org", false, "third-org/app")

	got, err := r.adapter.Repositories(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var want []domain.Repo
	for _, name := range append(shopRepos(150), "third-org/app") {
		repo, err := domain.ParseRepo(name)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, repo)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %d repositories, want %d, in order and without case:\n%v", len(got), len(want), got)
	}
	if n := r.fake.Count("GET", "/installation/repositories"); n != 3 {
		t.Errorf("the repositories took %d requests, want 2 pages for the big installation and 1 for the other", n)
	}
}

func TestRepositoriesWithNoInstallationIsEmpty(t *testing.T) {
	r := newRig(t)
	got, err := r.adapter.Repositories(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none", got, err)
	}
}

func TestRepositoriesKeepsTheCauseOfAForgeError(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		message string
		want    string
	}{
		"bad credentials": {401, "Bad credentials", "Bad credentials"},
		"rate limit":      {429, "API rate limit exceeded", "rate limit"},
		"server error":    {502, "Bad gateway", "Bad gateway"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.fake.AddInstallation("example-org", false, "example-org/shop-web")
			r.fake.FailListing(tc.status, tc.message)
			got, err := r.adapter.Repositories(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, %v; want an error naming %q", got, err, tc.want)
			}
			if got != nil {
				t.Errorf("an error came with a partial list: %v", got)
			}
		})
	}
}

func TestRepositoriesKeepsTheCauseWhenGitHubIsUnreachable(t *testing.T) {
	r := newRig(t)
	r.fake.Close()
	_, err := r.adapter.Repositories(context.Background())
	var netErr net.Error
	if !errors.As(err, &netErr) {
		t.Fatalf("got %v, want an error that is a network error", err)
	}
}

var _ domain.RepositoryLister = (*github.Adapter)(nil)
