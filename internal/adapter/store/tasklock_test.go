package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskKeepsItsFirstLockTakesWhatItsStartRanOnAndOnlyLiveTasksKeepTheirImages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	live, ended := newTask("t1", "r1"), newTask("t2", "r2")
	ended.State = domain.Done
	mustCreate(t, s, live)
	mustCreate(t, s, ended)
	first := domain.Lock{Repos: []domain.LockRepo{{Repo: "forge.example/acme/shop"}}, Images: domain.LockImages{Box: "box:6", Desk: "desk:6"}, Unknown: map[string]string{"box_image": "x"}}
	if _, err := s.KeepLock(ctx, live.ID, first); err != nil {
		t.Fatal(err)
	}
	got, err := s.KeepLock(ctx, live.ID, domain.Lock{Repos: []domain.LockRepo{{Repo: "other"}}, Images: domain.LockImages{Box: "box:7"}})
	if err != nil || got.Repos[0].Repo != first.Repos[0].Repo {
		t.Fatalf("a second lock gave %+v, %v, want the first kept", got, err)
	}
	if _, err := s.KeepLock(ctx, ended.ID, domain.Lock{Images: domain.LockImages{Box: "box:5"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.FillLock(ctx, live.ID, domain.Started{BoxImage: "sha256:b6"}); err != nil {
		t.Fatal(err)
	}
	if l, err := readLock(ctx, s.db, live.ID); err != nil || l.BoxImage != "sha256:b6" || len(l.Unknown) != 0 {
		t.Fatalf("the filled lock is %+v, %v", l, err)
	}
	if names, err := s.LockedImages(ctx); err != nil || !slices.Equal(names, []string{"box:6", "desk:6"}) {
		t.Fatalf("locked images %q, %v, want the live task's only", names, err)
	}
}

func TestALockGainsARepositoryClonedMidRunOnceAndRefusesAnotherCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	live := newTask("t1", "r1")
	mustCreate(t, s, live)
	l := domain.Lock{Layout: domain.LayoutPerRepo, Repos: []domain.LockRepo{{Repo: "forge.example/acme/shop", Commit: "c1", Tree: true}}}
	if _, err := s.KeepLock(ctx, live.ID, l); err != nil {
		t.Fatal(err)
	}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	for range 2 {
		if err := s.RecordClone(ctx, live.ID, docs, "d0c5"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordClone(ctx, live.ID, docs, "e1e1"); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("a clone at another commit gave %v, want refused", err)
	}
	got, err := readLock(ctx, s.db, live.ID)
	if err != nil || len(got.Repos) != 2 || !got.TreeOf(docs) || got.CommitOf(docs) != "d0c5" || got.Layout != domain.LayoutPerRepo {
		t.Fatalf("the kept lock is %+v, %v, want acme/docs's tree once at d0c5", got, err)
	}
	if err := s.RecordClone(ctx, "none", docs, "d0c5"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a clone of a task with no lock gave %v, want not found", err)
	}
}

func TestAPerRepositoryLockKeepsItsLayoutAndTakesEachRepositorysCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	live := newTask("t1", "r1")
	mustCreate(t, s, live)
	l := domain.Lock{Layout: domain.LayoutPerRepo, Repos: []domain.LockRepo{{Repo: "forge.example/acme/shop"}, {Repo: "forge.example/acme/lib"}}}
	if _, err := s.KeepLock(ctx, live.ID, l); err != nil {
		t.Fatal(err)
	}
	on := domain.Started{Commits: []domain.LockRepo{{Repo: "forge.example/acme/shop", Commit: "c1"}, {Repo: "forge.example/acme/lib", Commit: "c2"}}}
	if err := s.FillLock(ctx, live.ID, on); err != nil {
		t.Fatal(err)
	}
	got, err := readLock(ctx, s.db, live.ID)
	if err != nil || got.Layout != domain.LayoutPerRepo || got.Repos[0].Commit != "c1" || got.Repos[1].Commit != "c2" {
		t.Fatalf("the kept lock is %+v, %v, want the layout and both commits", got, err)
	}
}
