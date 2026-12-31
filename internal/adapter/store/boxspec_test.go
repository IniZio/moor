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
