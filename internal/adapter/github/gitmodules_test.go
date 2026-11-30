package github_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

func TestGitModulesAreReadAtTheDefaultHeadWithATokenThatOnlyReadsTheRepository(t *testing.T) {
	r := newRig(t)
	r.fake.SetTree("example-org/shop-web", githubtest.Tree{Commit: "8d1e04f9"})
	r.fake.SetFile("example-org/shop-web", "8d1e04f9", ".gitmodules", "[submodule \"ui\"]\n\turl = ../ui-kit.git\n")
	ctx := context.Background()
	head, err := r.adapter.DefaultCommit(ctx, "example-org/shop-web")
	if err != nil || head != "8d1e04f9" {
		t.Fatalf("head %q, %v", head, err)
	}
	file, err := r.adapter.FileAt(ctx, "example-org/shop-web", head, ".gitmodules")
	if err != nil || string(file) != "[submodule \"ui\"]\n\turl = ../ui-kit.git\n" {
		t.Fatalf("file %q, %v", file, err)
	}
	if none, err := r.adapter.FileAt(ctx, "example-org/shop-web", "0badc0de", ".gitmodules"); err != nil || none != nil {
		t.Errorf("a commit with no file gave %q, %v", none, err)
	}
	for _, q := range r.fake.TokenRequests() {
		if len(q.Repositories) != 1 || q.Repositories[0] != "shop-web" || len(q.Permissions) != 1 || q.Permissions["contents"] != "read" {
			t.Errorf("a token asked for %v on %v", q.Permissions, q.Repositories)
		}
	}
}

func TestAnEmptyRepositoryHasNoDefaultHead(t *testing.T) {
	r := newRig(t)
	if head, err := r.adapter.DefaultCommit(context.Background(), "example-org/shop-web"); err != nil || head != "" {
		t.Errorf("head %q, %v", head, err)
	}
}
