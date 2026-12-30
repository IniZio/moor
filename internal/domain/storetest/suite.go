// Package storetest holds the cases every task store must pass. The in-memory store and the
// database store run the same ones, so the memory one can stand in for the other in tests.
package storetest

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// Store is the five calls the task logic makes. It mirrors the interface in package task, which
// this package cannot import.
type Store interface {
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	ByKey(ctx context.Context, key domain.TaskKey) (domain.Task, error)
	LiveInGroup(ctx context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error)
	HasNewer(ctx context.Context, t domain.Task) (bool, error)
	RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error)
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
	HasNote(ctx context.Context, id domain.TaskID, text string) (bool, error)
	HasRunNote(ctx context.Context, id domain.TaskID, text string) (bool, error)
	Save(ctx context.Context, w domain.TaskWrite) (domain.Task, error)
}

// Subject is one empty store and a way to read back the event rows and result pages it holds, which Store cannot.
type Subject struct {
	Store  Store
	Events func(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error)
	// Page is the page or manifest stored with a version, domain.ErrNotFound for a version that has neither.
	Page func(ctx context.Context, id domain.TaskID, n int) (domain.ResultPage, error)
}

// Run runs every case on a fresh subject. Times in the cases keep to microseconds, the finest a
// database stores.
func Run(t *testing.T, fresh func(t *testing.T) Subject) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, Subject)
	}{
		{"round trip", roundTrip},
		{"plain-prompt task has no spec, event or key", plainPrompt},
		{"review prompt", reviewPrompt},
		{"missing rows", missing},
		{"duplicate id and key", duplicates},
		{"stale version", staleVersion},
		{"version bumps on every write", versionBumps},
		{"event seq must follow the stored one", badEvents},
		{"result versions", resultVersions},
		{"a refused result leaves the write undone", refusedResultUndoesWrite},
		{"result pages", resultPages},
		{"a result with no page", resultWithoutAPage},
		{"the output of a result", resultOutputs},
		{"the versions of the tables a page includes", includedVersions},
		{"a result published as files", resultManifests},
		{"withdrawn versions", withdrawnVersions},
		{"notes", notes},
		{"run notes", runNotes},
		{"live tasks in a group", liveInGroup},
		{"a newer task of the same work", hasNewer},
		{"the run ahead of a task", runAhead},
		{"returned values are copies", copies},
		{"a task keeps the arm run its Try gave it", armRun},
		{"a task with a Try's group ending needs an arm run", tryNeedsArmRun},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, fresh(t))
		})
	}
}
