package domain

import (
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

// OwnSpecFile is the file of the spec task id started with when no saved spec started it.
func OwnSpecFile(id TaskID) string { return OwnSpecDir + string(id) }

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
}

// StoredSpec is the newest version of the task spec in File.
type StoredSpec struct {
	File string
	SettingsVersion
}
