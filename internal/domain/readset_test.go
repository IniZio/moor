package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAGitModulesFileNamesTheRepositoriesOnTheOwnForgeOnly(t *testing.T) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	file := "[core]\n\turl = https://github.com/example-org/not-a-module\n" +
		"[submodule \"ui\"]\n\tpath = ui\n\turl = ../ui-kit.git\n" +
		"[submodule \"api\"]\n\turl = https://github.com/Example-Org/API.git\n" +
		"[submodule \"ssh\"]\n\turl = git@github.com:example-org/fonts.git\n" +
		"[submodule \"scp\"]\n\turl = ssh://git@github.com/example-org/icons\n" +
		"[submodule \"far\"]\n\turl = https://gitlab.com/example-org/elsewhere.git\n" +
		"[submodule \"deep\"]\n\turl = ./nested\n" +
		"[submodule \"again\"]\n\turl = ../ui-kit\n"
	want := []domain.Repo{
		{Host: "github.com", Path: "example-org/ui-kit"},
		{Host: "github.com", Path: "example-org/api"},
		{Host: "github.com", Path: "example-org/fonts"},
		{Host: "github.com", Path: "example-org/icons"},
	}
	if got := domain.GitModuleRepos([]byte(file), own); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAReadSetHoldsEachRepositoryOnceWithItsFirstReason(t *testing.T) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	skills := domain.Repo{Host: "github.com", Path: "example-org/skills"}
	s := domain.NewReadSet(own, []domain.Repo{ui, own}, []domain.Repo{skills, ui})
	want := []domain.ReadMember{{Repo: own, Reason: domain.ReadOwn}, {Repo: ui, Reason: domain.ReadSubmodule}, {Repo: skills, Reason: domain.ReadPin}}
	if !reflect.DeepEqual(s.Members, want) || s.Own != own {
		t.Errorf("members %+v", s.Members)
	}
}
