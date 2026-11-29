package skillpack_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

const shop = "repos/github.com/example-org/shop-web/"

func archiveFor(t *testing.T, p skillpack.Pack, host, path string) map[string]member {
	t.Helper()
	a, err := p.ArchiveFor(host, path)
	if err != nil {
		t.Fatal(err)
	}
	if a == nil {
		return map[string]member{}
	}
	return members(t, a)
}

func TestARepositorysNotesReachATaskOnThatRepositoryOnlyBesideTheTeamSkills(t *testing.T) {
	p := build(
		file("skills/audit/SKILL.md", "audit"),
		file(shop+"SKILL.md", "notes"), file(shop+"seed.sh", "echo seed\n"), file(shop+"fixtures/accounts.txt", "ana\n"),
		file(shop+"setup", "make setup\n"), file(shop+"patches/fix.patch", "diff\n"),
		file("repos/github.com/example-org/api/SKILL.md", "api notes"),
	)
	if p.Problem != "" {
		t.Fatalf("problem %q", p.Problem)
	}
	got := archiveFor(t, p, "github.com", "example-org/shop-web")
	want := map[string]string{
		"audit/SKILL.md": "audit", "repository-notes/SKILL.md": "notes",
		"repository-notes/seed.sh": "echo seed\n", "repository-notes/fixtures/accounts.txt": "ana\n",
	}
	if len(got) != len(want) {
		t.Fatalf("the shop's desk got %v", got)
	}
	for name, body := range want {
		if got[name].body != body {
			t.Errorf("%s = %q, want %q", name, got[name].body, body)
		}
	}
	if other := archiveFor(t, p, "github.com", "example-org/api"); other["repository-notes/SKILL.md"].body != "api notes" || other["repository-notes/seed.sh"].body != "" {
		t.Errorf("the api's desk got %v", other)
	}
	none := archiveFor(t, p, "github.com", "example-org/blog")
	if len(none) != 1 || none["audit/SKILL.md"].body != "audit" {
		t.Errorf("a repository with no notes got %v, want the team skills only", none)
	}
	if strings.Join(p.Names, ",") != "audit" {
		t.Errorf("the notes are listed among the team skills: %v", p.Names)
	}
}

func TestRepositoriesMatchTheHomesFoldersWithoutCase(t *testing.T) {
	p := build(file("repos/GitHub.com/Example-Org/Shop-Web/SKILL.md", "notes"), file("repos/GitHub.com/Example-Org/Shop-Web/setup", "make setup"))
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); got["repository-notes/SKILL.md"].body != "notes" {
		t.Errorf("got %v", got)
	}
	if got := p.SetupFor("github.com", "example-org/shop-web"); got != "make setup" {
		t.Errorf("setup %q", got)
	}
}

func TestARepositoryWithOnlyNotesAndNoTeamSkillsStillGetsAnArchive(t *testing.T) {
	p := build(file(shop+"SKILL.md", "notes"))
	if p.Archive != nil {
		t.Fatal("the team archive holds the notes")
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); len(got) != 1 || got["repository-notes/SKILL.md"].body != "notes" {
		t.Errorf("got %v", got)
	}
}

func TestTheSetupLineIsTheOneLineOfTheSetupFileAndNothingElseReadsIt(t *testing.T) {
	cases := map[string]struct{ setup, want, problem string }{
		"a line":          {"make setup\n", "make setup", ""},
		"no newline":      {"npm ci", "npm ci", ""},
		"blank":           {"\n", "", ""},
		"two lines":       {"make setup\nmake seed\n", "", "holds more than one line"},
		"a line inside a": {"echo a\\\n b", "", "holds more than one line"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := build(file(shop+"setup", c.setup))
			if got := p.SetupFor("github.com", "example-org/shop-web"); got != c.want {
				t.Errorf("setup %q, want %q", got, c.want)
			}
			wantProblem(t, p, c.problem)
			if got := archiveFor(t, p, "github.com", "example-org/shop-web"); len(got) != 0 {
				t.Errorf("a setup file alone placed %v", got)
			}
		})
	}
}

// wantProblem checks the pack's problem holds the text, or is empty when the text is.
func wantProblem(t *testing.T, p skillpack.Pack, text string) {
	t.Helper()
	if !strings.Contains(p.Problem, text) || (text == "" && p.Problem != "") {
		t.Errorf("problem %q, want one with %q", p.Problem, text)
	}
}

func TestNotesOverTheLimitsAreLeftOutAloneAndSayWhy(t *testing.T) {
	big := file(shop+"dump.txt", strings.Repeat("x", skillpack.MaxFileBytes+1))
	p := build(file("skills/audit/SKILL.md", "audit"), file(shop+"SKILL.md", "notes"), big, file(shop+"setup", "make setup"),
		file("repos/github.com/example-org/api/SKILL.md", "api notes"))
	if !strings.Contains(p.Problem, "The notes of github.com/example-org/shop-web are not placed: repos/github.com/example-org/shop-web/dump.txt is 513 KiB, over the cap of 512 KiB for one file.") {
		t.Errorf("problem %q", p.Problem)
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); len(got) != 1 {
		t.Errorf("the shop got %v, want the team skills only", got)
	}
	if got := archiveFor(t, p, "github.com", "example-org/api"); got["repository-notes/SKILL.md"].body != "api notes" || got["audit/SKILL.md"].body != "audit" {
		t.Errorf("another repository's notes or the team's skills went with it: %v", got)
	}
	if p.SetupFor("github.com", "example-org/shop-web") != "make setup" {
		t.Error("a notes problem took the setup line with it")
	}
}

func TestNotesWithNoSKILLFileAreNotPlacedAndSayWhy(t *testing.T) {
	p := build(file(shop+"seed.sh", "x"))
	if !strings.Contains(p.Problem, "repos/github.com/example-org/shop-web has no SKILL.md") {
		t.Errorf("problem %q", p.Problem)
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestTheNotesNameIsKeptForNotesSoADeskThatFindsItKnowsTheRepositoryHasThem(t *testing.T) {
	team := build(file("skills/repository-notes/SKILL.md", "mine"), file("skills/audit/SKILL.md", "audit"))
	if strings.Join(team.Names, ",") != "audit" || !strings.Contains(team.Problem, "skills/repository-notes, a name kept for a repository's notes") {
		t.Errorf("names %v, problem %q", team.Names, team.Problem)
	}
	pinned := build(file("skills/x/SKILL.md", "x"))
	pinned.Names = []string{"repository-notes"}
	if with := team.With(pinned); !strings.Contains(with.Problem, "The pinned skill repository-notes is not placed") {
		t.Errorf("problem %q", with.Problem)
	}
}

func TestPinnedSkillsKeepTheNotesAndSetupOfTheHome(t *testing.T) {
	p := build(file(shop+"SKILL.md", "notes"), file(shop+"setup", "make setup")).With(build(file("skills/pin/SKILL.md", "pin")))
	if p.SetupFor("github.com", "example-org/shop-web") != "make setup" {
		t.Error("the setup line was lost")
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); got["repository-notes/SKILL.md"].body != "notes" {
		t.Errorf("got %v", got)
	}
}

func TestAFolderHomeReadsTheNotesAndSetupOfItsRepositories(t *testing.T) {
	p := skillpack.ReadFS(fstest.MapFS{
		"skills/audit/SKILL.md": {Data: []byte("audit")},
		shop + "SKILL.md":       {Data: []byte("notes")}, shop + "setup": {Data: []byte("make setup\n")},
	})
	if p.Problem != "" || p.SetupFor("github.com", "example-org/shop-web") != "make setup" {
		t.Fatalf("problem %q, setup %q", p.Problem, p.SetupFor("github.com", "example-org/shop-web"))
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); got["repository-notes/SKILL.md"].body != "notes" || got["audit/SKILL.md"].body != "audit" {
		t.Errorf("got %v", got)
	}
}
