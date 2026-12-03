package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestRepoSpecVersionsAreKeptPerRepositoryAndRefuseAStaleBase(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "Oursky/Shop"}
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	if _, err := s.LatestRepoSpec(ctx, shop); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository with no spec: %v", err)
	}
	for i, text := range []string{"setup: a\n", "setup: b\n"} {
		v, err := s.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: shop, Base: i, Text: text, Note: "n", By: "mia", At: at})
		if err != nil || v.N != i+1 {
			t.Fatalf("save %d: %+v, %v", i, v, err)
		}
	}
	_, err := s.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: shop, Base: 1, Text: "setup: c\n", By: "mia", At: at})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a save on an older base: %v", err)
	}
	lower := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	if cur, err := s.LatestRepoSpec(ctx, lower); err != nil || cur.N != 2 || cur.Text != "setup: b\n" || cur.SavedBy != "mia" || !cur.SavedAt.Equal(at) {
		t.Fatalf("newest %+v, %v", cur, err)
	}
	if all, err := s.RepoSpecVersions(ctx, shop); err != nil || len(all) != 2 || all[0].N != 2 || all[1].N != 1 {
		t.Fatalf("versions %+v, %v", all, err)
	}
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	if v, err := s.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: other, Text: "setup: x\n", By: "mia", At: at}); err != nil || v.N != 1 {
		t.Fatalf("another repository starts at v1: %+v, %v", v, err)
	}
	var sha string
	if err := s.db.QueryRow(ctx, "SELECT sha FROM repo_specs WHERE repo = $1 AND version = 2", shop.Key()).Scan(&sha); err != nil || sha != domain.RepoSpecSha("setup: b\n") {
		t.Fatalf("sha %q, %v", sha, err)
	}
}
