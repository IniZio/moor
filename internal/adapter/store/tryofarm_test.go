package store

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTryOfArmGivesTheTryTheArmAndTheCaseOfTheTaskThatIsTheArmRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	for _, k := range []domain.Task{inArm("t1", "t1", 1), inArm("t2", "t1", 2), queuedAt("t3", 3), inArm("t4", "t4", 4)} {
		mustCreate(t, s, k)
	}
	tries := []domain.HomeTry{
		{TryStart: domain.TryStart{Spec: "quick check", Change: domain.HomeRefs{Ref: "drop-skill"}, N: 1}, By: "Mia", Tasks: []domain.TryTask{{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"}}},
		{TryStart: domain.TryStart{Spec: "quick check", Change: domain.HomeRefs{Ref: "drop-skill"}, N: 1}, By: "Mia", Tasks: []domain.TryTask{{Task: "t4", Arm: domain.ArmBase, Case: "acme/docs"}}},
	}
	var made []domain.TryID
	for _, try := range tries {
		id, err := s.AddTry(ctx, try)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, id)
	}
	got, ok, err := s.TryOfArm(ctx, "t1")
	if want := (domain.ArmOfTry{Try: made[0], Arm: domain.ArmCand, Case: "acme/shop"}); err != nil || !ok || got != want {
		t.Errorf("try of arm t1 = %+v, %v, %v, want %+v", got, ok, err, want)
	}
	got, ok, err = s.TryOfArm(ctx, "t4")
	if want := (domain.ArmOfTry{Try: made[1], Arm: domain.ArmBase, Case: "acme/docs"}); err != nil || !ok || got != want {
		t.Errorf("try of arm t4 = %+v, %v, %v, want %+v", got, ok, err, want)
	}
}

func TestTryOfArmIsFalseForATaskNoTryHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, queuedAt("t3", 3))
	mustCreate(t, s, inArm("t2", "t1", 2))
	if _, err := s.AddTry(ctx, domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", Change: domain.HomeRefs{Ref: "drop-skill"}, N: 1}, By: "Mia"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.TaskID{"t3", "t2", "t99", ""} {
		if got, ok, err := s.TryOfArm(ctx, id); err != nil || ok || got != (domain.ArmOfTry{}) {
			t.Errorf("try of arm %q = %+v, %v, %v, want none: no Try holds it", id, got, ok, err)
		}
	}
}
