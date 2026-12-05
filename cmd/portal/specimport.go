package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

var homeImporter = domain.ServicePerson("home-import")

// importHome saves each tasks/*.yaml with no version in the store as v1. The store refuses a second v1, so a file with a
// row, deleted or not, stays, and of two replicas importing together one saves it. A failed file is logged and skipped.
func importHome(ctx context.Context, specs *taskspec.Service, files fs.FS, from string) {
	names, err := fs.Glob(files, domain.SavedSpecDir+"*.yaml")
	if err != nil {
		slog.Warn("task specs not imported", "from", from, "err", err)
		return
	}
	for _, file := range names {
		text, err := fs.ReadFile(files, file)
		if err == nil {
			_, err = specs.Save(ctx, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Text: string(text), Note: "imported from " + from, By: homeImporter}})
		}
		var stale *domain.StaleSettingsError
		switch {
		case errors.As(err, &stale):
		case err != nil:
			slog.Warn("task spec not imported", "file", file, "from", from, "err", err)
		default:
			slog.Info("task spec imported", "file", file, "from", from)
		}
	}
}
