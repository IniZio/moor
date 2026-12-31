package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestDeletingABoxDeletesItsOwnLines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	b, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", State: domain.HeldBoxRunning, CreatedAt: at, ChangedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	file := "box/" + string(b.Key)
	if _, err := s.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: file, Text: "permissions:\n  hosts: [docs.example.org]\n", By: "kai", At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	if v, err := s.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("after the delete the Box's lines read %+v, %v, want none", v, err)
	}
}

func TestDeletingATaskBoxsLinesDeletesEveryVersionOnceAndLeavesOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	save := func(key domain.TaskID, base int) {
		t.Helper()
		if _, err := s.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.BoxSpecFile(key), Base: base, Text: "permissions:\n  hosts: [docs.example.org]\n", By: "kai", At: at}); err != nil {
			t.Fatal(err)
		}
	}
	save("41", 0)
	save("41", 1)
	save("42", 0)
	for range 2 {
		if err := s.DeleteBoxSpec(ctx, "41"); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := s.LatestTaskSpec(ctx, domain.BoxSpecFile("41")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("after the delete the task Box's lines read %+v, %v, want none", v, err)
	}
	if _, err := s.LatestTaskSpec(ctx, domain.BoxSpecFile("42")); err != nil {
		t.Errorf("another Box's lines went too: %v", err)
	}
	save("41", 0)
}
