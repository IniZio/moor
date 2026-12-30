package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func saveTaskSpec(t *testing.T, s *Store, file string, base int, text string) domain.SettingsVersion {
	t.Helper()
	v, err := s.SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Base: base, Text: text, Note: "n", By: "mia", At: specAt})
	if err != nil || v.N != base+1 {
		t.Fatalf("save %s on base %d: %+v, %v", file, base, v, err)
	}
	return v
}

func TestTaskSpecVersionsAreKeptPerFileNewestFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	file := "tasks/review.yaml"
	if _, err := s.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a file with no spec: %v", err)
	}
	saveTaskSpec(t, s, file, 0, "name: a\n")
	saveTaskSpec(t, s, file, 1, "name: b\n")
	saveTaskSpec(t, s, "tasks/other.yaml", 0, "name: x\n")
	if cur, err := s.LatestTaskSpec(ctx, file); err != nil || cur.N != 2 || cur.Text != "name: b\n" || cur.Note != "n" || cur.SavedBy != "mia" || !cur.SavedAt.Equal(specAt) {
		t.Fatalf("newest %+v, %v", cur, err)
	}
	if all, err := s.TaskSpecVersions(ctx, file); err != nil || len(all) != 2 || all[0].N != 2 || all[1].N != 1 {
		t.Fatalf("versions %+v, %v", all, err)
	}
	var sha string
	if err := s.db.QueryRow(ctx, "SELECT sha FROM task_specs WHERE file = $1 AND version = 2", file).Scan(&sha); err != nil || sha != domain.RepoSpecSha("name: b\n") {
		t.Fatalf("sha %q, %v", sha, err)
	}
}

func TestATaskSpecSaveOnAnOlderBaseIsRefused(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	file := "tasks/review.yaml"
	saveTaskSpec(t, s, file, 0, "name: a\n")
	saveTaskSpec(t, s, file, 1, "name: b\n")
	_, err := s.SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Base: 1, Text: "name: c\n", By: "mia", At: specAt})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a save on an older base: %v", err)
	}
	if all, _ := s.TaskSpecVersions(context.Background(), file); len(all) != 2 {
		t.Fatalf("a refused save left %d versions", len(all))
	}
}

func TestAnEmptyTextIsKeptAsTheNewestVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	file := "tasks/review.yaml"
	saveTaskSpec(t, s, file, 0, "name: a\n")
	saveTaskSpec(t, s, file, 1, "")
	if cur, err := s.LatestTaskSpec(ctx, file); err != nil || cur.N != 2 || cur.Text != "" {
		t.Fatalf("newest %+v, %v", cur, err)
	}
}

func TestOnlySavedTaskSpecsAreLive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	saveTaskSpec(t, s, "tasks/b.yaml", 0, "name: b1\n")
	saveTaskSpec(t, s, "tasks/b.yaml", 1, "name: b2\n")
	saveTaskSpec(t, s, "tasks/a.yaml", 0, "name: a1\n")
	saveTaskSpec(t, s, "task/t-1", 0, "name: own\n")
	live, err := s.LiveTaskSpecs(ctx)
	if err != nil || len(live) != 2 {
		t.Fatalf("live %+v, %v", live, err)
	}
	if live[0].File != "tasks/a.yaml" || live[0].N != 1 || live[1].File != "tasks/b.yaml" || live[1].N != 2 || live[1].Text != "name: b2\n" {
		t.Fatalf("live %+v", live)
	}
	if cur, err := s.LatestTaskSpec(ctx, "task/t-1"); err != nil || cur.Text != "name: own\n" {
		t.Fatalf("a task's own spec %+v, %v", cur, err)
	}
}

func TestTwoTaskSpecSavesOnOneBaseHaveOneWinner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	const racers = 8
	errs := make([]error, racers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range racers {
		wg.Go(func() {
			<-start
			_, errs[i] = s.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: "tasks/race.yaml", Text: "name: r\n", By: "mia", At: specAt})
		})
	}
	close(start)
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, domain.ErrStaleSettings):
			t.Errorf("racing save: %v, want success or ErrStaleSettings", err)
		}
	}
	if all, _ := s.TaskSpecVersions(ctx, "tasks/race.yaml"); won != 1 || len(all) != 1 {
		t.Errorf("%d saves won and %d versions exist, want one of each", won, len(all))
	}
}
