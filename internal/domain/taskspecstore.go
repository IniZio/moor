package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The two places a task spec lives in task_specs: a saved spec is tasks/<slug>.yaml, and the spec a task started
// with is task/<id>. Only a saved spec is listed, matched against events and run by schedules.
const (
	SavedSpecDir = "tasks/"
	OwnSpecDir   = "task/"
)

// ValidSpecFile refuses a file name that is neither a saved spec's nor a task's own.
func ValidSpecFile(file string) error {
	name, saved := strings.CutPrefix(file, SavedSpecDir)
	if saved {
		name, saved = strings.CutSuffix(name, ".yaml")
	}
	if !saved {
		name, saved = strings.CutPrefix(file, OwnSpecDir)
	}
	if !saved || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("%w: %q is neither tasks/<slug>.yaml nor task/<id>", ErrBadTaskSpec, file)
	}
	return nil
}

// ErrNoOwnSpec is the refusal to copy the own spec of a task that has none stored, as one started before own specs were.
var ErrNoOwnSpec = errors.New("the task has no stored prompt")

// SpecExistsError is a save as a slug that already has a row. A deleted saved task keeps its row, so it is taken too.
type SpecExistsError struct{ Slug string }

func (e *SpecExistsError) Error() string { return e.Slug + " is already a saved task" }

// SavedSpecFile is the file of the saved task a slug names. A slug is lowercase letters, digits and dashes.
func SavedSpecFile(slug string) (string, error) {
	ok := slug != "" && !strings.ContainsFunc(slug, func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z')
	})
	if !ok {
		return "", fmt.Errorf("%w: a saved task's name is lowercase letters, digits and dashes", ErrBadTaskSpec)
	}
	return SavedSpecDir + slug + ".yaml", nil
}

func SavedName(file string) SpecName {
	return SpecName(strings.TrimSuffix(strings.TrimPrefix(file, SavedSpecDir), ".yaml"))
}

// OwnSpecFile is the file of the spec task id started with when no saved spec started it.
func OwnSpecFile(id TaskID) string { return OwnSpecDir + string(id) }

// SpecFileOf is the file of the spec t started from: its saved spec's, else its own.
func SpecFileOf(t Task) string {
	if t.Spec != nil {
		return t.Spec.File
	}
	return OwnSpecFile(t.ID)
}

// SpecImport is the one import of the home's tasks/ into the portal's store, recorded once a pass saved every file
// that parses. From names the home it read; Skipped are the files that did not parse, each with its problem.
type SpecImport struct {
	From    string
	Skipped []SpecFile
}

// TaskSpecWrite is one save of a task spec as version Base+1. The store refuses any other base with
// ErrStaleSettings.
type TaskSpecWrite struct {
	File string
	Base int
	Text string
	Note string
	By   Person
	At   time.Time
}

// TaskSpecSave is a whole task spec document typed by a person, based on version Base of File. An empty Text
// deletes the spec.
type TaskSpecSave struct {
	File string
	SettingsSave
	// Merge lets a base that is no longer the newest version save when the person's changes from it merge onto the
	// newest text without a clash. A proposal's Apply leaves it off: it is stale once the spec moved.
	Merge bool
}

// StoredSpec is the newest version of the task spec in File, and its pause when one stops its automatic starts.
type StoredSpec struct {
	File string
	SettingsVersion
	Paused *SpecPause
}

// SpecPause is who paused a saved task and when. A paused saved task starts on no schedule and no pull request; Run by
// hand still starts it, and resuming fires nothing it missed.
type SpecPause struct {
	By Person
	At time.Time
}
