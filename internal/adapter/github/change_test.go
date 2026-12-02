package github_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestOpenChangeCommitsEachFileToANewBranchAsTheAppAndOpensAPullRequest(t *testing.T) {
	r := newRig(t)
	r.fake.SetBranchFile("example-org/team-home", "main", "repos/a/SKILL.md", "- old\n")
	page, err := r.adapter.OpenChange(context.Background(), "example-org/team-home", github.Change{
		Branch: "moor/task-7", Base: "main", Title: "Note the seed login", Body: "why",
		Files: []github.ChangeFile{{Path: "repos/a/SKILL.md", Text: "- new\n", BaseBlob: githubtest.BlobOf("- old\n")}, {Path: "repos/b/SKILL.md", Text: "- added\n"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	opened := r.fake.Opened()
	if len(opened) != 1 || page == "" || opened[0].Branch != "moor/task-7" || opened[0].Author != githubtest.AppLogin {
		t.Fatalf("opened %+v at %q", opened, page)
	}
	if text, _ := r.fake.BranchFile("example-org/team-home", "moor/task-7", "repos/b/SKILL.md"); text != "- added\n" {
		t.Errorf("the new file holds %q", text)
	}
	if text, _ := r.fake.BranchFile("example-org/team-home", "main", "repos/a/SKILL.md"); text != "- old\n" {
		t.Errorf("main changed to %q", text)
	}
}

func TestOpenChangeIsRefusedOverAFileThatMovedOn(t *testing.T) {
	r := newRig(t)
	r.fake.SetBranchFile("example-org/team-home", "main", "repos/a/SKILL.md", "- newer\n")
	_, err := r.adapter.OpenChange(context.Background(), "example-org/team-home", github.Change{
		Branch: "moor/task-8", Base: "main", Title: "t", Files: []github.ChangeFile{{Path: "repos/a/SKILL.md", Text: "- mine\n", BaseBlob: githubtest.BlobOf("- old\n")}},
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("err %v, want a conflict", err)
	}
}
