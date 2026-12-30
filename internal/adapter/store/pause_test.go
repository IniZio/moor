package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var pausedAt = time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)

func pause(t *testing.T, s *Store, file string, by domain.Person, at time.Time) {
	t.Helper()
	if err := s.PauseTaskSpec(context.Background(), file, domain.SpecPause{By: by, At: at}); err != nil {
		t.Fatal(err)
	}
}

func TestAPauseIsStateBesideTheSavedTaskNotAVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	saveTaskSpec(t, s, "tasks/audit.yaml", 0, "name: a\n")
	saveTaskSpec(t, s, "tasks/notes.yaml", 0, "name: n\n")
	pause(t, s, "tasks/audit.yaml", "mia", pausedAt)
	pause(t, s, "tasks/audit.yaml", "ken", pausedAt.Add(time.Hour))
	if p, err := s.TaskSpecPause(ctx, "tasks/audit.yaml"); err != nil || p == nil || p.By != "mia" || !p.At.Equal(pausedAt) {
		t.Fatalf("pause %+v, %v: a second pause keeps the first", p, err)
	}
	live, err := s.LiveTaskSpecs(ctx)
	if err != nil || len(live) != 2 || live[0].Paused == nil || live[0].Paused.By != "mia" || live[1].Paused != nil || live[0].N != 1 {
		t.Fatalf("live %+v, %v", live, err)
	}
	if vs, err := s.TaskSpecVersions(ctx, "tasks/audit.yaml"); err != nil || len(vs) != 1 {
		t.Fatalf("versions %+v, %v", vs, err)
	}
}

func TestResumeTakesThePauseOffAndRepeatsHarmlessly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	saveTaskSpec(t, s, "tasks/audit.yaml", 0, "name: a\n")
	pause(t, s, "tasks/audit.yaml", "mia", pausedAt)
	for range 2 {
		if err := s.ResumeTaskSpec(ctx, "tasks/audit.yaml"); err != nil {
			t.Fatal(err)
		}
	}
	if p, err := s.TaskSpecPause(ctx, "tasks/audit.yaml"); err != nil || p != nil {
		t.Fatalf("after resume %+v, %v", p, err)
	}
}
