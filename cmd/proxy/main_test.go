package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

func TestTreeBytesIsTheSumOfTheSizesOfTheFilesUnderTheFolder(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"a.txt": 3, "b.txt": 5, "sub/c.txt": 7} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := treeBytes(dir); got != 15 {
		t.Errorf("treeBytes is %d, want 15", got)
	}
}

var pinned = domain.Copy{
	Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web-ui"},
	Ref:  "refs/pull/7/head", Commit: "a1b2c3", PullRequests: domain.AccessWrite,
}

func TestACopyOpensFromItsOwnEntryAndGivesTheBytesOfItsFolder(t *testing.T) {
	var seed shadowforge.Seed
	open := openWith("https://portal.test", "7", func(_ context.Context, s shadowforge.Seed) (*shadowforge.Shadow, error) {
		seed = s
		return &shadowforge.Shadow{}, os.WriteFile(filepath.Join(s.Dir, "pack"), make([]byte, 4321), 0o600)
	})
	sh, bytes, err := open(context.Background(), pinned, func(context.Context) (string, error) { return "read-token", nil }, nil)
	if err != nil || sh == nil {
		t.Fatalf("the open gave %v, %v, want a copy", sh, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(seed.Dir) })
	if bytes != 4321 {
		t.Errorf("the open gave %d bytes, want the 4321 under the folder", bytes)
	}
	if seed.Repo != "example-org/shop-web-ui" || seed.Ref != "refs/pull/7/head" || seed.Commit != "a1b2c3" || seed.PullRequests != domain.AccessWrite {
		t.Errorf("the seed names %q at %q, %q, with pull requests %q, want the copy's entry", seed.Repo, seed.Ref, seed.Commit, seed.PullRequests)
	}
	if want := "https://portal.test/tasks/7/shadow"; seed.Page != want {
		t.Errorf("the seed's page is %q, want %q", seed.Page, want)
	}
	if tok, err := seed.Token(context.Background()); tok != "read-token" || err != nil {
		t.Errorf("the seed's token gave %q, %v, want the one the proxy gave", tok, err)
	}
}

func TestAFailedOpenRemovesTheFolderAndGivesTheError(t *testing.T) {
	var dir string
	boom := errors.New("clone failed")
	open := openWith("https://portal.test", "7", func(_ context.Context, s shadowforge.Seed) (*shadowforge.Shadow, error) {
		dir = s.Dir
		return nil, errors.Join(boom, os.WriteFile(filepath.Join(s.Dir, "half"), []byte("x"), 0o600))
	})
	sh, bytes, err := open(context.Background(), pinned, nil, nil)
	if !errors.Is(err, boom) || sh != nil || bytes != 0 {
		t.Errorf("the open gave %v, %d, %v, want no copy and the error", sh, bytes, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		_ = os.RemoveAll(dir)
		t.Errorf("the folder %s: %v, want it removed", dir, err)
	}
}
