package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestAFirstStartReadsNoOwnSpecForATaskAnOldReplicaWroteAndFailsOnAMissingOne(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	read := ownSpec(db)
	if v, err := read(ctx, domain.Task{ID: "old"}); err != nil || v.N != 0 {
		t.Errorf("a task an old replica wrote: %+v, %v, want none", v, err)
	}
	if _, err := read(ctx, domain.Task{ID: "gone", SpecVersion: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a task whose spec is missing: %v, want not found", err)
	}
	if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: "task/new", Text: "name: p\n", By: "ann", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if v, err := read(ctx, domain.Task{ID: "new", SpecVersion: 1}); err != nil || v.N != 1 || v.Text != "name: p\n" {
		t.Errorf("a task with its spec: %+v, %v", v, err)
	}
}
