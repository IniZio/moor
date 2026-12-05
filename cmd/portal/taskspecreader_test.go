package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

func specsInMoor(c *config) { c.specReader = "moor" }

func (r *tryRig) runDependencyCheck() domain.Task {
	r.t.Helper()
	before := r.ids()
	r.as(homeWriter).call(req{method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", json: true, body: `{"input":"example-org/shop-web"}`}).has(r.t, http.StatusOK)
	ids := newIDs(before, r.ids())
	if len(ids) != 1 {
		r.t.Fatalf("a Run started %v, want one task", ids)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	return h.load(ids[0])
}

func TestInMoorModeTheHomeIsImportedOnceAndARunPinsTheNewestSavedVersion(t *testing.T) {
	r := newTryRigWith(t, "", specsInMoor)
	db := r.app.store()
	ctx := context.Background()
	first := r.runDependencyCheck()
	v, err := db.TaskSpecAt(ctx, depFile, 1)
	if err != nil || v.Text != dependencySpec || v.SavedBy != homeImporter {
		t.Fatalf("the imported v1: %+v, %v", v, err)
	}
	if want := "imported from the home repository at " + string(first.HomeCommit); first.HomeCommit == "" || v.Note != want {
		t.Fatalf("note %q, want %q", v.Note, want)
	}
	if first.SpecVersion != 1 || first.Spec == nil || first.Spec.File != depFile {
		t.Fatalf("the first Run: spec %+v v%d, want %s v1", first.Spec, first.SpecVersion, depFile)
	}
	edited := strings.Replace(dependencySpec, "Check the dependencies.", "Check the dependencies again.", 1)
	text, _ := json.Marshal(edited)
	r.as(homeWriter).call(req{method: http.MethodPut, path: "/api/task-specs/dependency-check", json: true, body: `{"base":1,"text":` + string(text) + `}`}).has(t, http.StatusOK)
	second := r.runDependencyCheck()
	if second.SpecVersion != 2 || !strings.Contains(second.Prompt, "again") {
		t.Fatalf("the Run after a save: v%d %q, want v2 with the new prompt", second.SpecVersion, second.Prompt)
	}
	pinned, err := ownSpec(db)(ctx, first)
	if err != nil || pinned.N != 1 || pinned.Text != dependencySpec {
		t.Fatalf("the first task reads %+v, %v, want the v1 it started from", pinned, err)
	}
	r.as(homeWriter).call(get("", "/api/task-specs")).has(t, http.StatusOK, `"name":"Dependency check"`, `"name":"PR evidence"`)
}

func TestInHomeModeNothingIsImportedAndARunRecordsNoSpecVersion(t *testing.T) {
	r := newTryRigWith(t, "")
	tk := r.runDependencyCheck()
	if tk.SpecVersion != 0 {
		t.Fatalf("a home-mode Run recorded v%d", tk.SpecVersion)
	}
	if _, err := r.app.store().LatestTaskSpec(context.Background(), depFile); err == nil {
		t.Fatal("home mode imported the home")
	}
}

// Two replicas booting together import each file once; rows and tombstones stay; a bad file is skipped.
func TestTheImportKeepsRowsAndTwoReplicasImportEachFileOnce(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	specs := taskspec.New(db, taskSpecParser{}, systemClock{})
	save := func(file string, base int, text string) {
		if _, err := specs.Save(ctx, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Base: base, Text: text, By: "ann"}}); err != nil {
			t.Fatal(err)
		}
	}
	save("tasks/kept.yaml", 0, otherRepoSpec)
	save("tasks/gone.yaml", 0, prSpec)
	save("tasks/gone.yaml", 1, "")
	home := writeHome(t, map[string]string{
		"tasks/dependency-check.yaml": dependencySpec, "tasks/kept.yaml": prSpec, "tasks/gone.yaml": prSpec,
		"tasks/broken.yaml": "name: x\non:\n  push:\nprompt: p\n", "tasks/notes.txt": "ignored",
	})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { importHome(ctx, specs, os.DirFS(home), "the home folder") })
	}
	wg.Wait()
	want := map[string][]string{
		"tasks/dependency-check.yaml": {dependencySpec}, "tasks/kept.yaml": {otherRepoSpec}, "tasks/gone.yaml": {"", prSpec},
		"tasks/broken.yaml": nil, "tasks/notes.txt": nil,
	}
	for file, wantTexts := range want {
		if got := texts(t, db, file); !slices.Equal(got, wantTexts) {
			t.Errorf("%s: versions %q, want %q", file, got, wantTexts)
		}
	}
	if v, err := db.TaskSpecAt(ctx, "tasks/dependency-check.yaml", 1); err != nil || v.Note != "imported from the home folder" || v.SavedBy != homeImporter {
		t.Errorf("the import's note and saver: %+v, %v", v, err)
	}
}

func texts(t *testing.T, db *store.Store, file string) []string {
	t.Helper()
	vs, err := db.TaskSpecVersions(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		out = append(out, v.Text)
	}
	return out
}
