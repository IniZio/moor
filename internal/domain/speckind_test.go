package domain

import "testing"

func TestASpecChangeTellsItsDocumentByItsFile(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]SpecKind{
		"":                       RepoSpecKind,
		"tasks/pr-evidence.yaml": SavedTaskKind,
		"task/42":                TaskSpecKind,
		"settings":               SettingsKind,
	} {
		if got := (SpecChange{File: file}).Kind(); got != want {
			t.Errorf("the kind of file %q is %q, want %q", file, got, want)
		}
	}
}

func TestNoSavedTaskOrTaskSpecCanTakeTheNameOfTheSettings(t *testing.T) {
	t.Parallel()
	if err := ValidSpecFile(SettingsDoc); err == nil {
		t.Errorf("ValidSpecFile(%q) accepts the name the organisation settings keep their proposals under", SettingsDoc)
	}
}

func TestOnlyASavedTasksAndATasksOwnSpecAreTaskSpecs(t *testing.T) {
	t.Parallel()
	for kind, want := range map[SpecKind]bool{RepoSpecKind: false, SavedTaskKind: true, TaskSpecKind: true, SettingsKind: false} {
		if got := kind.OfTaskSpec(); got != want {
			t.Errorf("%q.OfTaskSpec() = %v, want %v", kind, got, want)
		}
	}
}

func TestOnlyARepoSpecABoxOrATaskSpecIsDecidedOnACard(t *testing.T) {
	t.Parallel()
	for kind, want := range map[SpecKind]bool{RepoSpecKind: true, BoxKind: true, SavedTaskKind: true, TaskSpecKind: true, SettingsKind: false} {
		if got := kind.OnCard(); got != want {
			t.Errorf("%q.OnCard() = %v, want %v", kind, got, want)
		}
	}
}
