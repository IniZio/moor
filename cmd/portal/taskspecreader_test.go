package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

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

func TestInMoorModeARunPinsTheNewestSavedVersion(t *testing.T) {
	t.Parallel()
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

func TestInMoorModeTheHomeIsImportedOnceEver(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	db := r.app.store()
	ctx := context.Background()
	if v, err := db.TaskSpecAt(ctx, depFile, 1); err != nil || v.Text != dependencySpec || v.SavedBy != homeImporter {
		t.Fatalf("the imported v1: %+v, %v", v, err)
	}

	// A file the home gains after the import starts nothing: not after a move, nor after a restart.
	later := map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, "tasks/later.yaml": spec("Later")}
	moved := r.commitHome(later)
	r.app.do(signed("push", "d-later", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	r.waitHomeHead(moved)
	r.lacksLater(db)

	later["tasks/later-too.yaml"] = spec("Later too")
	restartedAt := r.commitHome(later)
	r.app.close()
	p, err := assemble(ctx, r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	r.app.handler, r.portal = p.handler, p
	r.waitHomeHead(restartedAt)
	r.lacksLater(db)
}

func (r *tryRig) commitHome(files map[string]string) domain.Commit {
	r.t.Helper()
	hash, err := r.git.Commit("main", files)
	if err != nil {
		r.t.Fatal(err)
	}
	return domain.Commit(hash)
}

// waitHomeHead waits until a replica's fetch of commit has run every hook a home move calls, the import's first.
func (r *tryRig) waitHomeHead(commit domain.Commit) {
	r.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, r.cfg.database)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = conn.Close(ctx) })
	eventually(r.t, "the home head "+commit.Short(), func() bool {
		var head string
		err := conn.QueryRow(ctx, "SELECT commit FROM home_heads").Scan(&head)
		return err == nil && head == string(commit)
	})
}

func (r *tryRig) lacksLater(db *store.Store) {
	r.t.Helper()
	for _, file := range []string{"tasks/later.yaml", "tasks/later-too.yaml"} {
		if v, err := db.LatestTaskSpec(context.Background(), file); !errors.Is(err, domain.ErrNotFound) {
			r.t.Errorf("%s was imported after the import: %+v, %v", file, v, err)
		}
	}
	if body := r.as(homeWriter).call(get("", "/api/task-specs")).body; strings.Contains(body, `"name":"Later`) {
		r.t.Errorf("a home file added after the import is a saved task: %s", body)
	}
}

func TestInHomeModeNothingIsImportedAndARunRecordsNoSpecVersion(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
		wg.Go(func() { importHome(ctx, db, specs, os.DirFS(home), "the home folder") })
	}
	wg.Wait()
	hasVersions(t, db, map[string][]string{
		"tasks/dependency-check.yaml": {dependencySpec}, "tasks/kept.yaml": {otherRepoSpec}, "tasks/gone.yaml": {"", prSpec},
		"tasks/broken.yaml": nil, "tasks/notes.txt": nil,
	})
	if v, err := db.TaskSpecAt(ctx, "tasks/dependency-check.yaml", 1); err != nil || v.Note != "imported from the home folder" || v.SavedBy != homeImporter {
		t.Errorf("the import's note and saver: %+v, %v", v, err)
	}
	if imp, err := db.SpecImport(ctx); err != nil || imp.From != "the home folder" {
		t.Errorf("a file that does not parse kept the import from being recorded: %+v, %v", imp, err)
	}
}

func TestAnImportAReadFailedRecordsNothingAndTheNextPassTriesAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	specs := taskspec.New(db, taskSpecParser{}, systemClock{})
	home := writeHome(t, map[string]string{"tasks/dependency-check.yaml": dependencySpec, "tasks/unreadable.yaml/inside": "a folder, not a file"})
	importHome(ctx, db, specs, os.DirFS(home), "the home folder")
	if imp, err := db.SpecImport(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a pass with a file it could not read recorded the import: %+v, %v", imp, err)
	}
	if err := os.RemoveAll(filepath.Join(home, "tasks/unreadable.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "tasks/unreadable.yaml"), []byte(otherRepoSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	importHome(ctx, db, specs, os.DirFS(home), "the home folder")
	if _, err := db.SpecImport(ctx); err != nil {
		t.Fatalf("the next pass did not record the import: %v", err)
	}
	if got := texts(t, db, "tasks/unreadable.yaml"); !slices.Equal(got, []string{otherRepoSpec}) {
		t.Errorf("the next pass saved %q", got)
	}
}

// The slug rule is for new saved tasks. A home file whose name breaks it (capitals, underscores, dots) is imported,
// since the names the home already uses keep working.
func TestTheImportKeepsAHomeFileWhoseNameBreaksTheSlugRule(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	specs := taskspec.New(db, taskSpecParser{}, systemClock{})
	names := []string{"tasks/Dependency_Check.yaml", "tasks/nightly.audit.yaml", "tasks/ok-name1.yaml"}
	files := map[string]string{}
	for _, name := range names {
		if _, err := domain.SavedSpecFile(strings.TrimSuffix(strings.TrimPrefix(name, "tasks/"), ".yaml")); name != "tasks/ok-name1.yaml" && err == nil {
			t.Fatalf("%s no longer breaks the slug rule, so this test proves nothing", name)
		}
		files[name] = dependencySpec
	}
	importHome(ctx, db, specs, os.DirFS(writeHome(t, files)), "the home folder")
	want := map[string][]string{}
	for _, name := range names {
		want[name] = []string{dependencySpec}
	}
	hasVersions(t, db, want)
	if imp, err := db.SpecImport(ctx); err != nil || len(imp.Skipped) != 0 {
		t.Errorf("the import skipped a file for its name: %+v, %v", imp, err)
	}
}

// In moor the home holds no task specs: a Try of a home change to tasks/ alone is refused, and one to AGENTS.md runs the
// same saved spec on both arms, each at its own home commit.
func TestInMoorModeATryOfAChangeToTasksOnlyIsRefusedAndAnAgentsChangeRunsOneSpec(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	try := func(ref string) req {
		return req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"` + ref + `","base_ref":"main"}`}
	}
	edited := strings.Replace(dependencySpec, "Check the dependencies.", "Check the dependencies again.", 1)
	if _, err := r.git.Commit("tasks-only", map[string]string{depFile: edited, prSpecFile: evidenceSpec}); err != nil {
		t.Fatal(err)
	}
	before := r.ids()
	mia.call(try("tasks-only")).has(t, http.StatusUnprocessableEntity, "Task specs live in moor now. A change to tasks/ in the home has no effect.")
	if ids := newIDs(before, r.ids()); len(ids) != 0 {
		t.Fatalf("a refused Try started %v", ids)
	}
	agents, err := r.git.Commit("agents", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, "AGENTS.md": "Be brief.\n"})
	if err != nil {
		t.Fatal(err)
	}
	mia.call(try("agents")).has(t, http.StatusCreated)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	commits := map[domain.Commit]bool{}
	for _, id := range newIDs(before, r.ids()) {
		tk := h.load(id)
		if tk.SpecVersion != 1 || tk.Prompt != "Check the dependencies." {
			t.Errorf("an arm ran v%d %q, want the saved v1", tk.SpecVersion, tk.Prompt)
		}
		commits[tk.HomeCommit] = true
	}
	if len(commits) != 2 || !commits[domain.Commit(agents)] {
		t.Errorf("the arms ran at home commits %v, want main and %s", commits, agents)
	}
}

// noticeHome is a home folder whose last fetch failed.
type noticeHome struct{ folderHome }

func (h noticeHome) TaskSpecs(ctx context.Context) ([]domain.SpecFile, error) {
	files, err := h.folderHome.TaskSpecs(ctx)
	return append(files, domain.SpecFile{File: homeNotice, Problem: "The team home could not be fetched again."}), err
}

func TestInMoorModeAHomeFileTheImportSkippedIsListedWithItsProblemUntilSavedInMoor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	saved := taskspec.New(db, taskSpecParser{}, systemClock{})
	files := os.DirFS(writeHome(t, map[string]string{depFile: dependencySpec, "tasks/broken.yaml": "name: x\non:\n  push:\nprompt: p\n"}))
	importHome(ctx, db, saved, files, "the home folder")
	list := specReaders(config{specReader: "moor"}, noticeHome{folderHome{files}}, saved, db).list
	listed := func() map[string]string {
		t.Helper()
		got, err := list.TaskSpecs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range got {
			out[f.File] = f.Problem
		}
		return out
	}
	got := listed()
	if got["tasks/broken.yaml"] == "" || got[homeNotice] == "" {
		t.Fatalf("the skipped file and the home's notice are missing: %q", got)
	}
	if _, err := saved.Save(ctx, domain.TaskSpecSave{File: "tasks/broken.yaml", SettingsSave: domain.SettingsSave{Text: spec("Mended"), By: "ann"}}); err != nil {
		t.Fatal(err)
	}
	if problem, ok := listed()["tasks/broken.yaml"]; !ok || problem != "" {
		t.Errorf("after a save in moor the file is listed with %q (listed %v)", problem, ok)
	}
}

func hasVersions(t *testing.T, db *store.Store, want map[string][]string) {
	t.Helper()
	for file, wantTexts := range want {
		if got := texts(t, db, file); !slices.Equal(got, wantTexts) {
			t.Errorf("%s: versions %q, want %q", file, got, wantTexts)
		}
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
