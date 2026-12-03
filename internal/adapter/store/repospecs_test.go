package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var specAt = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

func saveSpec(t *testing.T, s *Store, repo domain.Repo, base int, text string) {
	t.Helper()
	v, err := s.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Base: base, Text: text, Note: "n", By: "mia", At: specAt})
	if err != nil || v.N != base+1 {
		t.Fatalf("save on base %d: %+v, %v", base, v, err)
	}
}

func TestRepoSpecVersionsAreKeptPerRepositoryNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "Oursky/Shop"}
	if _, err := s.LatestRepoSpec(ctx, shop); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository with no spec: %v", err)
	}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	lower := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	if cur, err := s.LatestRepoSpec(ctx, lower); err != nil || cur.N != 2 || cur.Text != "setup: b\n" || cur.SavedBy != "mia" || !cur.SavedAt.Equal(specAt) {
		t.Fatalf("newest %+v, %v", cur, err)
	}
	if all, err := s.RepoSpecVersions(ctx, shop); err != nil || len(all) != 2 || all[0].N != 2 || all[1].N != 1 {
		t.Fatalf("versions %+v, %v", all, err)
	}
	saveSpec(t, s, domain.Repo{Host: "github.com", Path: "oursky/other"}, 0, "setup: x\n")
	var sha string
	if err := s.db.QueryRow(ctx, "SELECT sha FROM repo_specs WHERE repo = $1 AND version = 2", shop.Key()).Scan(&sha); err != nil || sha != domain.RepoSpecSha("setup: b\n") {
		t.Fatalf("sha %q, %v", sha, err)
	}
}

func TestARepoSpecSaveOnAnOlderBaseIsRefused(t *testing.T) {
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	_, err := s.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shop, Base: 1, Text: "setup: c\n", By: "mia", At: specAt})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a save on an older base: %v", err)
	}
}
