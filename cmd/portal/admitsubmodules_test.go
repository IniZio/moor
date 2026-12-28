package main

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// submoduleRead is shop-web at a default branch whose .gitmodules declares urls, with the App installed on installed.
func submoduleRead(urls []string, installed ...domain.Repo) *readSets {
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": gitModules(urls...)}}
	return newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return installed, nil }, nil)
}

func startOf(reads *readSets) error {
	return admitReads(reads)(context.Background(), domain.Task{ID: "t1", Repo: shopWeb})
}

func TestASubmoduleTheAppIsNotInstalledOnStartsAndIsLeftOut(t *testing.T) {
	t.Parallel()
	reads := submoduleRead([]string{"../ui-kit.git"}, shopWeb)
	if err := startOf(reads); err != nil {
		t.Fatalf("the start got %v, want it to pass", err)
	}
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
	if err != nil || len(s.Members) != 1 || len(s.LeftOut) != 1 || s.LeftOut[0] != ui {
		t.Fatalf("a running task's read set %+v, left out %+v, %v: want its own repository alone and ui-kit left out", s.Members, s.LeftOut, err)
	}
}

func TestSeveralSubmodulesTheAppIsNotInstalledOnAreAllLeftOut(t *testing.T) {
	t.Parallel()
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	reads := submoduleRead([]string{"../ui-kit.git", "../billing.git", "../admin-tools.git"}, shopWeb, ui)
	if err := startOf(reads); err != nil {
		t.Fatalf("the start got %v, want it to pass", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
	billing := domain.Repo{Host: "github.com", Path: "example-org/billing"}
	if err != nil || len(s.LeftOut) != 2 || s.LeftOut[0] != billing || s.LeftOut[1] != adminTools {
		t.Fatalf("left out %+v, %v: want billing and admin-tools in the order .gitmodules names them", s.LeftOut, err)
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
