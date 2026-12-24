package domain

import "testing"

func TestASpecChangeTellsItsDocumentByItsFile(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]SpecKind{
		"":                       RepoSpecKind,
		"tasks/pr-evidence.yaml": SavedTaskKind,
		"task/42":                TaskSpecKind,
	} {
		if got := (SpecChange{File: file}).Kind(); got != want {
			t.Errorf("the kind of file %q is %q, want %q", file, got, want)
		}
	}
}

func TestOnlyASavedTasksAndATasksOwnSpecAreTaskSpecs(t *testing.T) {
	t.Parallel()
	for kind, want := range map[SpecKind]bool{RepoSpecKind: false, SavedTaskKind: true, TaskSpecKind: true} {
		if got := kind.OfTaskSpec(); got != want {
			t.Errorf("%q.OfTaskSpec() = %v, want %v", kind, got, want)
		}
	}
}
