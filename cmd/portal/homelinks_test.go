package main

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheHomeLinksItsFilesOnlyWhenItIsARepository(t *testing.T) {
	t.Parallel()
	var cfg config
	if homeFiles(cfg) != nil {
		t.Error("a portal with no home repository links files")
	}
	cfg.home.repo = domain.Repo{Host: "github.com", Path: "example-org/team-home"}
	got, ok := homeFiles(cfg).FileURL("tasks/pr-evidence.yaml", "9a8b7c6")
	if want := "https://github.com/example-org/team-home/blob/9a8b7c6/tasks/pr-evidence.yaml"; !ok || got != want {
		t.Errorf("link = %q, %v, want %q", got, ok, want)
	}
}
