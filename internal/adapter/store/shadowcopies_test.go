package store

import (
	"context"
	"reflect"
	"testing"
	"time"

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

// A task of an arm reads what its arm made in its own repository from the stored copy, whichever task of the arm
// saved it, and reads its own row in the old table only when the arm has no copy of that repository.
func TestATasksShadowComesFromItsArmsCopyOfItsOwnRepositoryBeforeTheOldRow(t *testing.T) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	createArmTask(t, s, "1", "1", shop)
	createArmTask(t, s, "2", "1", shop)
	createArmTask(t, s, "3", "3", shop)
	createArmTask(t, s, "4", "4", shop)
	old := domain.ShadowSaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "old"}}}, Bundle: []byte("old objects")}
	fresh := domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "fresh"}}}, Bundle: []byte("fresh objects")}
	for _, id := range []domain.TaskID{"1", "3"} {
		if err := s.SaveShadow(ctx, id, old); err != nil {
			t.Fatal(err)
		}
	}
	// Task 1 has a row in each table, under another spelling of its repository. Task 3 has an old row and a copy of
	// another repository only. Task 4 has a copy and no old row.
	if _, err := s.SaveCopy(ctx, "1", domain.Repo{Host: "Forge.Example", Path: "Acme/Shop"}, 0, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCopy(ctx, "3", docs, 0, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCopy(ctx, "4", shop, 0, fresh); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[domain.TaskID]domain.ShadowSaved{
		"1": {Made: fresh.Made, Bundle: fresh.Bundle},
		"2": {Made: fresh.Made, Bundle: fresh.Bundle},
		"3": old,
		"4": {Made: fresh.Made, Bundle: fresh.Bundle},
	} {
		if got, err := s.ShadowSaved(ctx, id); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("task %s: ShadowSaved is %+v %v, want %+v", id, got, err, want)
		}
		if got, err := s.ShadowMade(ctx, id); err != nil || !reflect.DeepEqual(got, want.Made) {
			t.Errorf("task %s: ShadowMade is %+v %v, want %+v", id, got, err, want.Made)
		}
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
		if got, err := s.ShadowSaved(ctx, id); err != nil || !reflect.DeepEqual(got, old) {
			t.Errorf("task %s: ShadowSaved is %+v %v, want %+v", id, got, err, old)
		}
	}
	wantNoShadow(t, s, "3")
}
