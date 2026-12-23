package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

func createArmTask(t *testing.T, s *Store, id string, arm domain.TaskID, repo domain.Repo) {
	t.Helper()
	task := newTask(id, "r"+domain.Revision(id))
	task.ArmRun, task.Repo = arm, repo
	w := domain.TaskWrite{Task: task, Create: true, Events: []domain.EventRow{{Task: domain.TaskID(id), Seq: 1, At: time.Unix(1, 0), Kind: domain.KindNote}}}
	if _, err := s.Save(context.Background(), w); err != nil {
		t.Fatal(err)
	}
}

func wantShadow(t *testing.T, s *Store, id domain.TaskID, want domain.ShadowSaved) {
	t.Helper()
	ctx := context.Background()
	if got, err := s.ShadowSaved(ctx, id); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("task %s: ShadowSaved is %+v %v, want %+v", id, got, err, want)
	}
	if got, err := s.ShadowMade(ctx, id); err != nil || !reflect.DeepEqual(got, want.Made) {
		t.Errorf("task %s: ShadowMade is %+v %v, want %+v", id, got, err, want.Made)
	}
}

// A task of an arm reads what its arm made in its own repository from the stored copy, whichever task of the arm
// saved it, and reads its own row in the old table only when the arm has no copy of that repository.
func TestATasksShadowComesFromItsArmsCopyOfItsOwnRepositoryBeforeTheOldRow(t *testing.T) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	for _, id := range []string{"1", "3", "4"} {
		createArmTask(t, s, id, domain.TaskID(id), shop)
	}
	createArmTask(t, s, "2", "1", shop)
	old := domain.ShadowSaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "old"}}}, Bundle: []byte("old objects")}
	fresh := domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "fresh"}}}, Bundle: []byte("fresh objects")}
	for _, id := range []domain.TaskID{"1", "3"} {
		if err := s.SaveShadow(ctx, id, old); err != nil {
			t.Fatal(err)
		}
	}
	// Task 1 has a row in each table, the copy under another spelling of its repository. Task 3 has an old row and a
	// copy of another repository only. Task 4 has a copy and no old row.
	for arm, repo := range map[domain.TaskID]domain.Repo{"1": {Host: "Forge.Example", Path: "Acme/Shop"}, "3": docs, "4": shop} {
		if _, err := s.SaveCopy(ctx, arm, repo, 0, fresh); err != nil {
			t.Fatal(err)
		}
	}
	made := domain.ShadowSaved{Made: fresh.Made, Bundle: fresh.Bundle}
	for id, want := range map[domain.TaskID]domain.ShadowSaved{"1": made, "2": made, "3": old, "4": made} {
		wantShadow(t, s, id, want)
	}
}

// A task with a row in the old table only, and a task that no Try measures, read as before.
func TestATaskWithOnlyAnOldShadowRowOrNoArmReadsTheOldRow(t *testing.T) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "", shop)
	createArmTask(t, s, "2", "2", shop)
	old := domain.ShadowSaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "old"}}}, Bundle: []byte("old objects")}
	for _, id := range []domain.TaskID{"1", "2"} {
		if err := s.SaveShadow(ctx, id, old); err != nil {
			t.Fatal(err)
		}
		wantShadow(t, s, id, old)
	}
	wantNoShadow(t, s, "3")
}

// Of two writes that read the same version, the second stores nothing and says another save got there first, however
// the two are timed: the statement itself holds only while the stored version is the one read.
func TestASecondWriteFromTheSameReadStoresNothing(t *testing.T) {
	for _, read := range []int64{0, 1} {
		t.Run(fmt.Sprintf("after reading %d", read), func(t *testing.T) { secondWriteStoresNothing(t, read) })
	}
}

func secondWriteStoresNothing(t *testing.T, read int64) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "1", shop)
	for v := range read {
		if _, err := s.SaveCopy(ctx, "1", shop, v, domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "a"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	a, h, p := copyKey("1", shop)
	key := [3]string{a, h, p}
	first := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "a"}, {Name: "first"}}}
	second := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "a"}, {Name: "second"}}}
	if v, err := s.writeCopy(ctx, key, read, nil, madeDoc(t, first), []byte("first")); err != nil || v != read+1 {
		t.Fatalf("the first write gave version %d %v, want %d", v, err, read+1)
	}
	if v, err := s.writeCopy(ctx, key, read, nil, madeDoc(t, second), []byte("second")); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the second write from the same read gave version %d %v, want pgx.ErrNoRows", v, err)
	}
	got, _, err := s.LoadCopy(ctx, "1", shop, 0)
	if err != nil || got.Version != read+1 || !reflect.DeepEqual(got.Made, first) || string(got.Bundle) != "first" {
		t.Errorf("the stored copy is %+v %v, want the first write's at version %d", got, err, read+1)
	}
}

func madeDoc(t *testing.T, m domain.ShadowMade) []byte {
	t.Helper()
	_, made, err := copyDocs(domain.CopySaved{Made: m})
	if err != nil {
		t.Fatal(err)
	}
	return made
}
