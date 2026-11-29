package github_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheDefaultHeadGivesTheBlobIdsOfTheDependencyFilesWithNoCheckout(t *testing.T) {
	r := newRig(t)
	r.fake.SetDefaultBranch("example-org/shop-web", "trunk")
	r.fake.SetTree("example-org/shop-web", githubtest.Tree{Commit: "8d1e04f9", Files: map[string]string{
		"package-lock.json": "b1", "web/yarn.lock": "b2", "README.md": "b3", "Makefile": "b4",
	}})
	head, err := r.adapter.DefaultHead(context.Background(), "example-org/shop-web", domain.DependencyFile)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(head.Files, func(a, b domain.DepFile) int { return strings.Compare(a.Path, b.Path) })
	want := []domain.DepFile{{Path: "Makefile", Blob: "b4"}, {Path: "package-lock.json", Blob: "b1"}, {Path: "web/yarn.lock", Blob: "b2"}}
	if head.Branch != "trunk" || head.Commit != "8d1e04f9" || !slices.Equal(head.Files, want) {
		t.Errorf("head = %+v", head)
	}
}

func TestATreeTooLargeForOneReadGivesNoKey(t *testing.T) {
	r := newRig(t)
	r.fake.SetTree("example-org/shop-web", githubtest.Tree{Commit: "8d1e04f9", Files: map[string]string{"go.sum": "b1"}, Truncated: true})
	if _, err := r.adapter.DefaultHead(context.Background(), "example-org/shop-web", domain.DependencyFile); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("err = %v", err)
	}
}
