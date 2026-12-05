package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

var homeImporter = domain.ServicePerson("home-import")

// importHome saves each tasks/*.yaml with no version in the store as v1, once ever: a pass that saved every file that
// parses records the import, and no later pass, after a home move or a restart, reads the home again. A pass a read or
// the store failed records nothing, so the next tries again. The store refuses a second v1, so a file with a row,
// deleted or not, stays, and of two replicas importing together one saves it. A file that does not parse is skipped,
// and the import keeps its problem.
func importHome(ctx context.Context, db *store.Store, specs *taskspec.Service, files fs.FS, from string) {
	switch _, err := db.SpecImport(ctx); {
	case err == nil:
		return
	case !errors.Is(err, domain.ErrNotFound):
		slog.Warn("task specs not imported", "from", from, "err", err)
		return
	}
	names, err := fs.Glob(files, domain.SavedSpecDir+"*.yaml")
	if err != nil {
		slog.Warn("task specs not imported", "from", from, "err", err)
		return
	}
	whole, imp := true, domain.SpecImport{From: from}
	for _, file := range names {
		problem, err := importFile(ctx, specs, files, file, from)
		if err != nil {
			slog.Warn("task spec not imported", "file", file, "from", from, "err", err)
			whole = false
		}
		if problem != "" {
			imp.Skipped = append(imp.Skipped, domain.SpecFile{File: file, Problem: problem})
		}
	}
	if !whole {
		return
	}
	if err := db.MarkSpecImport(ctx, imp); err != nil {
		slog.Warn("task spec import not recorded", "from", from, "err", err)
	}
}

// importFile saves file as v1 unless the store holds it. A file that does not parse is no failure: it gives its
// problem.
func importFile(ctx context.Context, specs *taskspec.Service, files fs.FS, file, from string) (string, error) {
	text, err := fs.ReadFile(files, file)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if f := yamlfile.ParseSpecFile(file, text); !f.Valid() {
		slog.Warn("task spec not imported", "file", file, "from", from, "problem", f.Problem)
		return f.Problem, nil
	}
	_, err = specs.Save(ctx, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Text: string(text), Note: "imported from " + from, By: homeImporter}})
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
	case err != nil:
		return "", fmt.Errorf("save: %w", err)
	default:
		slog.Info("task spec imported", "file", file, "from", from)
	}
	return "", nil
}
