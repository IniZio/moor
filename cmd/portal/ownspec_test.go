package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestAFirstStartReadsNoOwnSpecForATaskAnOldReplicaWroteAndFailsOnAMissingOne(t *testing.T) {
	t.Parallel()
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

func TestAFirstStartReadsTheSavedSpecVersionTheTaskStartedFrom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	read := ownSpec(db)
	for base, text := range []string{"name: a\n", "name: b\n"} {
		if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: "tasks/a.yaml", Base: base, Text: text, By: "ann", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	saved := domain.Task{ID: "run", Spec: &domain.Spec{Name: "a", File: "tasks/a.yaml"}, SpecVersion: 1}
	if v, err := read(ctx, saved); err != nil || v.N != 1 || v.Text != "name: a\n" {
		t.Errorf("a task started from v1 of a saved spec, after v2: %+v, %v", v, err)
	}
}

func TestAPublishTakesTheResultWordsOfTheSpecVersionTheTaskHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	const spec = "name: Regression check\non:\n  workflow_dispatch:\nprompt: p\n"
	for base, text := range []string{spec, spec + "results:\n  Pass: pass\n  Regression: fail\n"} {
		if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: "tasks/regression.yaml", Base: base, Text: text, By: "ann", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(ctx context.Context, t domain.Task) (domain.ResultWords, error) {
		spec, err := taskSpecOf(db)(ctx, t)
		return spec.Words(), err
	}
	run := domain.Task{ID: "run", Spec: &domain.Spec{Name: "Regression check", File: "tasks/regression.yaml"}, SpecVersion: 1}
	if words, err := read(ctx, run); err != nil || !reflect.DeepEqual(words, domain.DefaultResultWords) {
		t.Errorf("v1 lists no words: %+v, %v, want none for the defaults", words, err)
	}
	run.SpecVersion = 2
	want := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	if words, err := read(ctx, run); err != nil || !reflect.DeepEqual(words, want) {
		t.Errorf("v2: %+v, %v, want %+v", words, err, want)
	}
	if words, err := read(ctx, domain.Task{ID: "plain"}); err != nil || !reflect.DeepEqual(words, domain.DefaultResultWords) {
		t.Errorf("a task with no stored spec: %+v, %v", words, err)
	}
}
