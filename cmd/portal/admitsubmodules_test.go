package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// submoduleRead is shop-web at a default branch whose .gitmodules declares urls, with the App installed on installed.
func submoduleRead(urls []string, installed ...domain.Repo) *readSets {
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": gitModules(urls...)}}
	return newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return installed, nil }, nil)
}

func startOf(reads *readSets) error {
	return admitReads(reads)(context.Background(), domain.Task{ID: "t1", Repo: shopWeb})
}

func TestASubmoduleTheAppIsNotInstalledOnFailsTheStartAndSaysSo(t *testing.T) {
	t.Parallel()
	reads := submoduleRead([]string{"../ui-kit.git"}, shopWeb)
	err := startOf(reads)
	var refused *machine.RefusedStart
	want := "example-org/ui-kit is a submodule of example-org/shop-web, but the GitHub App is not installed on it. " +
		"Install the App on it, or remove the submodule. A permissions line cannot help."
	if !errors.As(err, &refused) || refused.Reason != want {
		t.Fatalf("the start got %v, want it refused with %q", err, want)
	}
	if s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), ""); err != nil || len(s.Members) != 1 {
		t.Fatalf("a running task's read set %+v, %v: want its own repository alone", s.Members, err)
	}
}

func TestSeveralSubmodulesTheAppIsNotInstalledOnAreNamedTogether(t *testing.T) {
	t.Parallel()
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	err := startOf(submoduleRead([]string{"../ui-kit.git", "../billing.git", "../admin-tools.git"}, shopWeb, ui))
	var refused *machine.RefusedStart
	want := "example-org/billing and example-org/admin-tools are submodules of example-org/shop-web, but the GitHub App is not installed on them. " +
		"Install the App on them, or remove the submodules. A permissions line cannot help."
	if !errors.As(err, &refused) || refused.Reason != want {
		t.Fatalf("the start got %v, want it refused with %q", err, want)
	}
}

func TestASubmoduleTheAppIsInstalledOnStartsAndIsRead(t *testing.T) {
	t.Parallel()
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	reads := submoduleRead([]string{"../ui-kit.git"}, shopWeb, ui)
	if err := startOf(reads); err != nil {
		t.Fatalf("a submodule the App covers refused the start: %v", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
	if err != nil || len(s.Members) != 2 || s.Members[1] != (domain.ReadMember{Repo: ui, Reason: domain.ReadSubmodule}) {
		t.Fatalf("read set %+v, %v: want the submodule read", s.Members, err)
	}
}

func TestARepositoryWithNoSubmodulesStartsWhateverTheAppIsInstalledOn(t *testing.T) {
	t.Parallel()
	if err := startOf(submoduleRead(nil)); err != nil {
		t.Fatalf("a repository with no submodules refused the start: %v", err)
	}
}

func TestASettingsWithNoAppRefuseNoStartForSubmodules(t *testing.T) {
	t.Parallel()
	reads := newReadSets(stubForge{fail: errNoApp}, nil, nil)
	if err := startOf(reads); err != nil {
		t.Fatalf("settings with no App refused the start: %v", err)
	}
}
