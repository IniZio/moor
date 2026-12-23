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
