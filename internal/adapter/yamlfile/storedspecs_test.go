package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func specText(name string) string {
	return "name: " + name + "\non:\n  workflow_dispatch:\nprompt: p\n"
}

func stored(file string, n int, text string) domain.StoredSpec {
	return domain.StoredSpec{File: file, SettingsVersion: domain.SettingsVersion{N: n, Text: text}}
}

func TestStoredSpecsKeepTheBrokenOnesWithTheirErrorAndTheirVersion(t *testing.T) {
	got := yamlfile.StoredSpecs([]domain.StoredSpec{
		stored("tasks/a-evidence.yaml", 3, specText("PR evidence")),
		stored("tasks/b-broken.yaml", 1, "name: b\non:\n  push:\nprompt: p\n"),
		stored("tasks/c-copy.yaml", 2, specText("pr EVIDENCE")),
	})
	if len(got) != 3 || !got[0].Valid() || got[0].Spec.Name != "PR evidence" || got[0].Version != 3 {
		t.Fatalf("got %+v, want the evidence spec at v3 first", got)
	}
	if got[1].Valid() || !strings.Contains(got[1].Problem, "line 3") || !strings.Contains(got[1].Problem, "push") || strings.Contains(got[1].Problem, "invalid file") {
		t.Errorf("broken spec problem = %q", got[1].Problem)
	}
	if got[2].Valid() || got[2].Version != 2 || !strings.Contains(got[2].Problem, "tasks/a-evidence.yaml") {
		t.Errorf("a repeated name must say which file has it first: %+v", got[2])
	}
}
