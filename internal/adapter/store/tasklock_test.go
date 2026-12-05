package store

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskKeepsItsFirstLockTakesWhatItsStartRanOnAndOnlyLiveTasksKeepTheirImages(t *testing.T) {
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
