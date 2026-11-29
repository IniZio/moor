package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTaskPlacesListsTheMachinesATaskRanOnSinceTheTimeByTheTasksOwnTimes(t *testing.T) {
	s := freshStore(t)
	other := domain.Repo{Host: "forge.example", Path: "acme/api"}
	ran := func(id string, rev domain.Revision, repo domain.Repo, machine domain.RunnerID, created, ended time.Time) {
		t.Helper()
		task := newTask(id, rev)
		task.Repo, task.Runner, task.CreatedAt, task.EndedAt = repo, machine, created, ended
		mustCreate(t, s, task)
	}
	day := 24 * time.Hour
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ran("t1", "r1", newTask("x", "r").Repo, "m1", base.Add(-40*day), base.Add(-10*day))
	ran("t2", "r2", newTask("x", "r").Repo, "m2", base.Add(-40*day), time.Time{})
	ran("t3", "r3", other, "m1", base.Add(-5*day), time.Time{})
	ran("t4", "r4", other, "", base.Add(-1*day), time.Time{})
	ran("t5", "r5", other, "m1", base.Add(-6*day), base.Add(-4*day))

	got, err := s.TaskPlaces(context.Background(), base.Add(-30*day))
	if err != nil {
		t.Fatal(err)
	}
	shopOnM1 := domain.WarmPlace{Repo: newTask("x", "r").Repo, Machine: "m1"}
	want := []domain.WarmPlace{{Repo: other, Machine: "m1"}, shopOnM1}
	if !slices.Equal(got, want) {
		t.Errorf("places %+v, want %+v: a task counts from its end or else its creation, and one with no machine counts nowhere", got, want)
	}
}
