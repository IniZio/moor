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

// A checkout note keeps its left-out names whatever words ended it: the rows an earlier release stored end in other
// words, and the page draws them with the words of this one.
func TestACheckoutNoteSplitsOffTheNamesItLeftOutWhateverWordsEndedIt(t *testing.T) {
	for name, c := range map[string]struct{ note, before, names string }{
		"now":        {"main at 5f0e2b19c4d7" + domain.LeftOutLead + "a/b, c/d" + domain.LeftOutTail, "main at 5f0e2b19c4d7", "a/b, c/d"},
		"an earlier": {"main at 5f0e2b19c4d7, left out a/b (public, not covered by the GitHub App)", "main at 5f0e2b19c4d7", "a/b"},
		"none":       {"main at 5f0e2b19c4d7", "main at 5f0e2b19c4d7", ""},
	} {
		if before, names := domain.SplitLeftOut(c.note); before != c.before || names != c.names {
			t.Errorf("%s: split %q into %q and %q, want %q and %q", name, c.note, before, names, c.before, c.names)
		}
	}
}
