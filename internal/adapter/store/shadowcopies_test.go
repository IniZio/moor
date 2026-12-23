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

func wantShadow(t *testing.T, s *Store, id domain.TaskID, want domain.ShadowMade) {
	t.Helper()
	if got, err := s.ShadowMade(context.Background(), id); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("task %s: ShadowMade is %+v %v, want %+v", id, got, err, want)
	}
}

// A task of an arm reads what its arm made in its own repository from the stored copy, whichever task of the arm
// saved it, and reads nothing when its arm holds no copy of that repository, as another arm's copy or the arm's copy of
// another repository is not it.
func TestATasksShadowComesFromItsArmsCopyOfItsOwnRepository(t *testing.T) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	for _, id := range []string{"1", "3", "4", "5"} {
		createArmTask(t, s, id, domain.TaskID(id), shop)
	}
	createArmTask(t, s, "2", "1", shop)
	fresh := domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "fresh"}}}, Bundle: []byte("fresh objects")}
	// Arm 1 holds a copy of its repository under another spelling. Arm 3 holds a copy of another repository only. Arm 4
	// holds a copy of its repository, and arm 5 none.
	for arm, repo := range map[domain.TaskID]domain.Repo{"1": {Host: "Forge.Example", Path: "Acme/Shop"}, "3": docs, "4": shop} {
		if _, err := s.SaveCopy(ctx, arm, repo, 0, fresh); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[domain.TaskID]domain.ShadowMade{"1": fresh.Made, "2": fresh.Made, "3": {}, "4": fresh.Made, "5": {}} {
		wantShadow(t, s, id, want)
	}
}

// A task whose only row is in the older table, shadow_made, reads as having made nothing, whether it has no arm run or
// its arm holds no copy.
func TestATaskWithOnlyARowOfTheOlderTableReadsAsNothing(t *testing.T) {
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "", shop)
	createArmTask(t, s, "2", "2", shop)
	for _, id := range []string{"1", "2"} {
		if _, err := s.db.Exec(ctx, `INSERT INTO shadow_made (task_id, made, bundle) VALUES ($1, '{"Branches":[{"Name":"old"}]}', 'old objects')`, id); err != nil {
			t.Fatal(err)
		}
		wantNoShadow(t, s, domain.TaskID(id))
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
