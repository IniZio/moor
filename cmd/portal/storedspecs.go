package main

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/taskspec"
	"github.com/IniZio/moor/internal/web"
)

// storedSpecs lists the store's saved specs, at the home commit skills come from, beside the home's notices and the
// home files the import skipped.
type storedSpecs struct {
	home  homeSource
	specs *taskspec.Service
	db    *store.Store
}

func (s storedSpecs) TaskSpecs(ctx context.Context) ([]domain.SpecFile, error) {
	home, err := s.home.TaskSpecs(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the one caller of the home wraps it
	}
	var commit domain.Commit
	if h, ok := s.home.(*homeRepo); ok {
		commit = h.head()
	}
	files, err := s.at(ctx, commit)
	if err != nil {
		return nil, err
	}
	skipped, err := s.skipped(ctx)
	notices := slices.DeleteFunc(home, func(f domain.SpecFile) bool { return strings.HasPrefix(f.File, domain.SavedSpecDir) })
	return append(append(files, skipped...), notices...), err
}

// skipped are the home files the import could not parse, each with its problem, until a person saves that file here.
func (s storedSpecs) skipped(ctx context.Context) ([]domain.SpecFile, error) {
	imp, err := s.db.SpecImport(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the task spec import: %w", err)
	}
	rows, err := s.db.LiveTaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("saved task specs: %w", err)
	}
	return slices.DeleteFunc(imp.Skipped, func(f domain.SpecFile) bool {
		return slices.ContainsFunc(rows, func(r domain.StoredSpec) bool { return r.File == f.File })
	}), nil
}

func (s storedSpecs) at(ctx context.Context, commit domain.Commit) ([]domain.SpecFile, error) {
	live, err := s.specs.Live(ctx)
	if err != nil {
		return nil, fmt.Errorf("saved task specs: %w", err)
	}
	files := yamlfile.StoredSpecs(live)
	for i := range files {
		files[i].Commit = commit
	}
	return files, nil
}

// specReader keeps the saved specs, lists the specs tasks start from, at gives those at a home ref, if any, and tryHome
// refuses a Try that cannot change what its arms run, if any.
type specReader struct {
	saved   *taskspec.Service
	list    web.SpecSource
	at      func(ctx context.Context, ref string) ([]domain.SpecFile, error)
	tryHome func(ctx context.Context, refs domain.HomeRefs) error
	// versions are the saved versions a spec Try runs, only while tasks start from them.
	versions inbound.SavedSpecs
}

// errTasksOnly refuses a Try whose home change is to task spec files alone, which in moor change nothing it runs.
var errTasksOnly = &domain.BadTryError{Why: "Task specs live in moor now. A change to tasks/ in the home has no effect"}

// tasksOnlyTry refuses a Try whose candidate home differs from its baseline in tasks/*.yaml files alone.
func tasksOnlyTry(h *homeRepo) func(ctx context.Context, refs domain.HomeRefs) error {
	return func(ctx context.Context, refs domain.HomeRefs) error {
		cand, err := h.treeAt(ctx, refs.Ref)
		if err != nil {
			return err
		}
		base, err := h.treeAt(ctx, refs.BaseRef)
		if err != nil {
			return err
		}
		changed := changedFiles(cand, base)
		if len(changed) > 0 && !slices.ContainsFunc(changed, notTaskSpec) {
			return errTasksOnly
		}
		return nil
	}
}

func notTaskSpec(file string) bool {
	ok, _ := path.Match(domain.SavedSpecDir+"*.yaml", file)
	return !ok
}

// changedFiles are the paths whose blob differs between two trees, or that one of them lacks.
func changedFiles(a, b map[string]string) []string {
	var out []string
	for file, blob := range a {
		if b[file] != blob {
			out = append(out, file)
		}
	}
	for file := range b {
		if _, ok := a[file]; !ok {
			out = append(out, file)
		}
	}
	return out
}

// specReaders reads the home's specs, or in moor the store's saved specs, each at the home commit skills come from.
func specReaders(cfg config, home homeSource, saved *taskspec.Service, db *store.Store) specReader {
	h, isRepo := home.(*homeRepo)
	out := specReader{saved: saved, list: home}
	switch {
	case !cfg.specsInMoor() && isRepo:
		out.at = h.TaskSpecsAt
	case cfg.specsInMoor():
		stored := storedSpecs{home, saved, db}
		out.list, out.versions = stored, saved
		if isRepo {
			out.tryHome = tasksOnlyTry(h)
			// The home holds no task specs in moor, so a Try's home ref changes skills and AGENTS.md alone: each arm
			// runs the same live saved spec, at its own home commit, by design.
			out.at = func(ctx context.Context, ref string) ([]domain.SpecFile, error) {
				snap, err := h.snapshotAt(ctx, ref)
				if err != nil {
					return nil, err
				}
				return stored.at(ctx, domain.Commit(snap.Commit))
			}
		}
	}
	return out
}
