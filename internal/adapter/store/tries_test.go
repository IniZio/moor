package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskKeepsItsNewestUsageAndItsLockTakesTheFirstModel(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	locked, bare := newTask("t1", "r1"), newTask("t2", "r2")
	mustCreate(t, s, locked)
	mustCreate(t, s, bare)
	if _, err := s.KeepLock(ctx, locked.ID, domain.Lock{Repo: "forge.example/acme/shop", Unknown: map[string]string{"model": "not read yet"}}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.Usage{{Steps: 3, Tokens: 900, Model: "model-a"}, {Steps: 7, Tokens: 2100, Model: "model-b"}} {
		if err := s.KeepUsage(ctx, locked.ID, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.KeepUsage(ctx, bare.ID, domain.Usage{Steps: 1, Tokens: 10}); err != nil {
		t.Fatalf("a task with no lock keeps its usage: %v", err)
	}
	got, err := s.Usages(ctx, []domain.TaskID{locked.ID, bare.ID, "t9"})
	if err != nil || len(got) != 2 || got[locked.ID] != (domain.Usage{Steps: 7, Tokens: 2100, Model: "model-b"}) {
		t.Fatalf("usages %+v, %v", got, err)
	}
	if l, err := readLock(ctx, s.db, locked.ID); err != nil || l.Model != "model-a" || len(l.Unknown) != 0 {
		t.Fatalf("the lock is %+v, %v, want the first model and nothing unknown", l, err)
	}
}

func TestATryKeepsItsTasksInStartOrder(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	for _, id := range []string{"t1", "t2", "t3", "t4"} {
		mustCreate(t, s, newTask(id, domain.Revision("r"+id)))
	}
	in := domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", HomeRef: "drop-skill", N: 1}, By: "Mia", Tasks: []domain.TryTask{
		{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"},
		{Task: "t2", Arm: domain.ArmBase, Case: "acme/shop"},
		{Task: "t3", Arm: domain.ArmCand, Case: "acme/docs"},
		{Task: "t4", Arm: domain.ArmBase, Case: "acme/docs"},
	}}
	id, err := s.AddTry(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadTry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec != in.Spec || got.HomeRef != in.HomeRef || got.By != "Mia" || !slices.Equal(got.Tasks, in.Tasks) || !slices.Equal(got.Cases, []string{"acme/shop", "acme/docs"}) {
		t.Fatalf("loaded %+v, want %+v", got, in)
	}
	if _, err := s.LoadTry(ctx, id+1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a try that is not there gave %v", err)
	}
}
