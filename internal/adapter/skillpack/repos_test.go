package skillpack_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

const (
	shopKey = "github.com/example-org/shop-web"
	shop    = "repos/" + shopKey + "/"
	api     = "repos/github.com/example-org/api/"
)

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

// bodies is what an archive holds, as path to text.
func bodies(m map[string]member) map[string]string {
	out := map[string]string{}
	for name, v := range m {
		out[name] = v.body
	}
	return out
}

func wantArchive(t *testing.T, got map[string]member, want map[string]string) {
	t.Helper()
	if g := bodies(got); len(g) != len(want) {
		t.Errorf("the archive holds %v, want %v", g, want)
		return
	}
	for name, body := range want {
		if got[name].body != body {
			t.Errorf("%s = %q, want %q", name, got[name].body, body)
		}
	}
}

func TestARepositoryHasManySkillsAndOnlyATaskOnThatRepositoryGetsThemBesideTheTeamSkills(t *testing.T) {
	p := build(
		file("skills/audit/SKILL.md", "audit"),
		file(shop+"run-locally/SKILL.md", "run"), file(shop+"run-locally/scripts/dev.sh", "make dev\n"),
		file(shop+"seed-data/SKILL.md", "seed"), file(shop+"limits/SKILL.md", "limits"),
		file(api+"smoke/SKILL.md", "smoke"),
	)
	if p.Problem != "" {
		t.Fatalf("problem %q", p.Problem)
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{
		"audit/SKILL.md": "audit", "run-locally/SKILL.md": "run", "run-locally/scripts/dev.sh": "make dev\n",
		"seed-data/SKILL.md": "seed", "limits/SKILL.md": "limits", ".repository-skills": "limits\nrun-locally\nseed-data\n",
	})
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/api"), map[string]string{
		"audit/SKILL.md": "audit", "smoke/SKILL.md": "smoke", ".repository-skills": "smoke\n",
	})
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/blog"), map[string]string{"audit/SKILL.md": "audit"})
	if strings.Join(p.Names, ",") != "audit" {
		t.Errorf("a repository's skills are listed among the organisation skills: %v", p.Names)
	}
	got := p.PlacedFor("github.com", "example-org/shop-web")
	if !slices.Equal(got.Team, []string{"audit"}) || !slices.Equal(got.Repository, []string{"limits", "run-locally", "seed-data"}) || len(got.Replaced) != 0 {
		t.Errorf("placed %+v", got)
	}
	if got := p.PlacedFor("github.com", "example-org/blog"); !slices.Equal(got.Team, []string{"audit"}) || len(got.Repository) != 0 {
		t.Errorf("a repository with no skills was placed %+v", got)
	}
}

func TestARepositoryWithSkillsAndNoTeamSkillsStillGetsAnArchive(t *testing.T) {
	p := build(file(shop+"run-locally/SKILL.md", "run"))
	if p.Archive != nil {
		t.Fatal("the team archive holds a repository's skill")
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n"})
}

func TestARepositorysSkillWinsOverATeamOrPinnedSkillOfTheSameNameForItsOwnTasksOnly(t *testing.T) {
	p := build(file("skills/audit/SKILL.md", "team audit"), file("skills/lint/SKILL.md", "team lint"), file(shop+"audit/SKILL.md", "shop audit"), file(shop+"seed-data/SKILL.md", "seed")).
		With(build(file("skills/pinned/SKILL.md", "pinned")), build(file("skills/limits/SKILL.md", "pinned limits")))
	p = p.With() // the home's repository skills survive being combined again
	got := archiveFor(t, p, "github.com", "example-org/shop-web")
	if got["audit/SKILL.md"].body != "shop audit" || got["lint/SKILL.md"].body != "team lint" || got["pinned/SKILL.md"].body != "pinned" {
		t.Errorf("the shop got %v", bodies(got))
	}
	placed := p.PlacedFor("github.com", "example-org/shop-web")
	if !slices.Equal(placed.Team, []string{"limits", "lint", "pinned"}) || !slices.Equal(placed.Repository, []string{"audit", "seed-data"}) || !slices.Equal(placed.Replaced, []string{"audit"}) {
		t.Errorf("placed %+v", placed)
	}
	if other := archiveFor(t, p, "github.com", "example-org/api"); other["audit/SKILL.md"].body != "team audit" || len(other) != 4 {
		t.Errorf("another repository's desk got %v", bodies(other))
	}
	pinnedClash := build(file(shop+"limits/SKILL.md", "shop limits")).With(build(file("skills/limits/SKILL.md", "pinned limits")))
	if got := archiveFor(t, pinnedClash, "github.com", "example-org/shop-web"); got["limits/SKILL.md"].body != "shop limits" {
		t.Errorf("the pinned skill won over the repository's: %v", bodies(got))
	}
}

func TestRepositoryNotesIsNoLongerAReservedName(t *testing.T) {
	p := build(file("skills/repository-notes/SKILL.md", "team"), file(shop+"repository-notes/SKILL.md", "shop"))
	if p.Problem != "" || strings.Join(p.Names, ",") != "repository-notes" {
		t.Errorf("names %v, problem %q", p.Names, p.Problem)
	}
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); got["repository-notes/SKILL.md"].body != "shop" {
		t.Errorf("got %v", bodies(got))
	}
}

func TestASkillFileDirectlyInARepositorysFolderIsNotReadAndIsReportedWhileItsFoldersStay(t *testing.T) {
	p := build(file(shop+"SKILL.md", "old notes"), file(shop+"seed.sh", "x"), file(shop+"run-locally/SKILL.md", "run"))
	wantProblem(t, p, "repos/"+shopKey+"/SKILL.md is no longer read, so it is not placed: move it into a folder")
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n"})
	only := build(file(shop+"SKILL.md", "old notes"))
	wantProblem(t, only, "move it into a folder")
	if got := archiveFor(t, only, "github.com", "example-org/shop-web"); len(got) != 0 {
		t.Errorf("a loose SKILL.md was placed %v", bodies(got))
	}
}

func TestTheSetupFileIsReadByNothingAndThePatchesFolderIsNeverASkill(t *testing.T) {
	p := build(
		file(shop+"setup", "make setup\n"), file(shop+"patches/fix.patch", "diff\n"), file(shop+"patches/extra/SKILL.md", "not a skill"),
		file(shop+"run-locally/SKILL.md", "run"),
	)
	if p.Problem != "" {
		t.Fatalf("problem %q", p.Problem)
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n"})
	if got := archiveFor(t, build(file(shop+"setup", "make setup\n"), file(shop+"patches/a/SKILL.md", "x")), "github.com", "example-org/shop-web"); len(got) != 0 {
		t.Errorf("a setup file or a patches folder placed %v", bodies(got))
	}
}

func TestThePatchFilesOfARepositoryApplyInNameOrderAndAFolderInsideIsNotOne(t *testing.T) {
	p := build(file(shop+"patches/b.patch", "diff b\n"), file(shop+"patches/a.patch", "diff a\n"), file(shop+"patches/extra/SKILL.md", "x"))
	got := p.PatchesFor("github.com", "Example-Org/Shop-Web")
	if p.Problem != "" || !slices.Equal(got, []skillpack.Patch{{Name: "a.patch", Diff: "diff a\n"}, {Name: "b.patch", Diff: "diff b\n"}}) {
		t.Errorf("problem %q, patches %v", p.Problem, got)
	}
	if got := p.PatchesFor("github.com", "example-org/api"); got != nil {
		t.Errorf("another repository got %v", got)
	}
	if got := p.With().PatchesFor("github.com", "example-org/shop-web"); len(got) != 2 {
		t.Errorf("the patches after the pins were added: %v", got)
	}
}

func TestABinaryPatchLeavesOutEveryPatchOfItsRepositoryAndSaysWhy(t *testing.T) {
	p := build(file(shop+"patches/a.patch", "diff a\n"), file(shop+"patches/b.patch", "bin\x00"), file(api+"patches/c.patch", "diff c\n"))
	wantProblem(t, p, "The patches of "+shopKey+" are not placed: "+shop+"patches/b.patch is a binary file")
	if got := p.PatchesFor("github.com", "example-org/shop-web"); got != nil {
		t.Errorf("patches %v", got)
	}
	if got := p.PatchesFor("github.com", "example-org/api"); len(got) != 1 {
		t.Errorf("another repository's patches %v", got)
	}
}

func TestAFolderThatIsNoSkillIsLeftOutAndNamedWhileTheRepositorysOtherSkillsStay(t *testing.T) {
	p := build(file(shop+"good/SKILL.md", "x"), file(shop+"fixtures/accounts.txt", "ana\n"), file(shop+"Bad_Name/SKILL.md", "x"))
	for _, want := range []string{"repos/" + shopKey + "/fixtures has no SKILL.md", "repos/" + shopKey + "/Bad_Name is not named in lower case letters, digits and hyphens"} {
		wantProblem(t, p, want)
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"good/SKILL.md": "x", ".repository-skills": "good\n"})
}

func TestRepositoriesMatchTheHomesFoldersWithoutCase(t *testing.T) {
	p := build(file("repos/GitHub.com/Example-Org/Shop-Web/run-locally/SKILL.md", "run"), file("repos/GitHub.com/Example-Org/Shop-Web/setup", "make setup"))
	if got := archiveFor(t, p, "github.com", "example-org/shop-web"); got["run-locally/SKILL.md"].body != "run" {
		t.Errorf("got %v", bodies(got))
	}
}

func TestAHomeSetupFileIsNeitherReadNorAProblemNorListedForItsRepository(t *testing.T) {
	for _, setup := range []string{"make setup\n", "make setup\nmake seed\n", "echo a\\\n b"} {
		p := build(file(shop+"setup", setup))
		wantProblem(t, p, "")
		if got := archiveFor(t, p, "github.com", "example-org/shop-web"); len(got) != 0 {
			t.Errorf("a setup file alone placed %v", bodies(got))
		}
		if repos := p.Repositories(); len(repos) != 0 {
			t.Errorf("a setup file alone lists %v", repos)
		}
	}
}

// wantProblem checks the pack's problem holds the text, or is empty when the text is.
func wantProblem(t *testing.T, p skillpack.Pack, text string) {
	t.Helper()
	if !strings.Contains(p.Problem, text) || (text == "" && p.Problem != "") {
		t.Errorf("problem %q, want one with %q", p.Problem, text)
	}
}

func TestAFileOverALimitLeavesOutOnlyItsOwnSkillAndSaysWhy(t *testing.T) {
	link := file(shop+"linked/SKILL.md", "x")
	link.Symlink = true
	cases := map[string]struct {
		bad  skillpack.File
		want string
	}{
		"over its cap": {file(shop+"big/dump.txt", strings.Repeat("x", skillpack.MaxFileBytes+1)), "repos/" + shopKey + "/big/dump.txt is 513 KiB, over the cap of 512 KiB for one file"},
		"a binary":     {file(shop+"big/x.png", "PNG\x00\x01"), "repos/" + shopKey + "/big/x.png is a binary file, and a skill holds text files only"},
		"a link":       {link, "repos/" + shopKey + "/linked/SKILL.md is a link, and a skill holds plain files only"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			bad := strings.SplitN(strings.TrimPrefix(c.bad.Path, shop), "/", 2)[0]
			p := build(file("skills/audit/SKILL.md", "audit"), file(shop+bad+"/SKILL.md", "x"), c.bad, file(shop+"good/SKILL.md", "good"), file(shop+"setup", "make setup"), file(api+"smoke/SKILL.md", "smoke"))
			wantProblem(t, p, "The skill "+bad+" of "+shopKey+" is not placed: "+c.want+".")
			wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"audit/SKILL.md": "audit", "good/SKILL.md": "good", ".repository-skills": "good\n"})
			wantArchive(t, archiveFor(t, p, "github.com", "example-org/api"), map[string]string{"audit/SKILL.md": "audit", "smoke/SKILL.md": "smoke", ".repository-skills": "smoke\n"})
		})
	}
}

func TestTheSkillsOfOneRepositoryTogetherKeepTheLimitsOfOneFolderAndOverThemLeavesOutThatRepositorysSkillsAlone(t *testing.T) {
	big := func(name string) skillpack.File {
		return skillpack.File{Path: name, Size: skillpack.MaxFileBytes, Read: func() ([]byte, error) { return bytes.Repeat([]byte("x"), skillpack.MaxFileBytes), nil }}
	}
	var bytesOver []skillpack.File
	for i := range 9 {
		bytesOver = append(bytesOver, big(shop+"skill-"+string(rune('a'+i))+"/notes.txt"))
	}
	var filesOver []skillpack.File
	for i := 0; i <= skillpack.MaxFiles; i++ {
		filesOver = append(filesOver, file(shop+"skill-"+string(rune('a'+i%2))+"/f"+strings.Repeat("x", i/26)+string(rune('a'+i%26))+".md", "x"))
	}
	for name, c := range map[string]struct {
		files []skillpack.File
		want  string
	}{
		"too many bytes in all": {bytesOver, "over the cap of 4 MiB in all"},
		"too many files":        {filesOver, "over the cap of 500 files"},
	} {
		t.Run(name, func(t *testing.T) {
			files := append([]skillpack.File{file("skills/audit/SKILL.md", "audit"), file(shop+"skill-a/SKILL.md", "a"), file(api+"smoke/SKILL.md", "smoke"), file(shop+"setup", "make setup")}, c.files...)
			p := build(files...)
			wantProblem(t, p, "The skills of "+shopKey+" are not placed: ")
			wantProblem(t, p, c.want)
			wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"audit/SKILL.md": "audit"})
			wantArchive(t, archiveFor(t, p, "github.com", "example-org/api"), map[string]string{"audit/SKILL.md": "audit", "smoke/SKILL.md": "smoke", ".repository-skills": "smoke\n"})
		})
	}
	// Two repositories each under the limits make more than one folder holds, which no limit counts.
	var both []skillpack.File
	for i := range 5 {
		both = append(both, big(shop+"skill-"+string(rune('a'+i))+"/SKILL.md"), big(api+"skill-"+string(rune('a'+i))+"/SKILL.md"))
	}
	if p := build(both...); p.Problem != "" {
		t.Errorf("the limits were counted across repositories: %q", p.Problem)
	}
}

func TestPinnedSkillsKeepTheRepositorySkillsOfTheHome(t *testing.T) {
	p := build(file(shop+"run-locally/SKILL.md", "run")).With(build(file("skills/pin/SKILL.md", "pin")))
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"pin/SKILL.md": "pin", "run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n"})
}

func TestAFolderHomeReadsTheRepositorySkillsOfItsRepositories(t *testing.T) {
	p := skillpack.ReadFS(fstest.MapFS{
		"skills/audit/SKILL.md":       {Data: []byte("audit")},
		shop + "run-locally/SKILL.md": {Data: []byte("run")},
	})
	if p.Problem != "" {
		t.Fatalf("problem %q", p.Problem)
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"audit/SKILL.md": "audit", "run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n"})
}

func TestARepositorysTeamNotesReachOnlyItsOwnTasksAsARootFileOfTheArchive(t *testing.T) {
	notes := "- Subjects read [WP-n] area: what. <!-- from: task/7, kind: repo -->\n"
	p := build(file("skills/audit/SKILL.md", "audit"), file(shop+skillpack.NotesFile, notes), file(api+"smoke/SKILL.md", "smoke"), file(api+"notes.md", "not notes"))
	if p.Problem != "" {
		t.Fatalf("problem %q", p.Problem)
	}
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"audit/SKILL.md": "audit", skillpack.TeamNotesFile: notes})
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/api"), map[string]string{
		"audit/SKILL.md": "audit", "smoke/SKILL.md": "smoke", ".repository-skills": "smoke\n",
	})
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/blog"), map[string]string{"audit/SKILL.md": "audit"})
	both := build(file(shop+skillpack.NotesFile, notes), file(shop+"run-locally/SKILL.md", "run")).With()
	wantArchive(t, archiveFor(t, both, "github.com", "Example-Org/Shop-Web"), map[string]string{
		"run-locally/SKILL.md": "run", ".repository-skills": "run-locally\n", skillpack.TeamNotesFile: notes,
	})
}

func TestTeamNotesThatAreALinkOrBinaryAreLeftOutAndNamed(t *testing.T) {
	link := file(shop+skillpack.NotesFile, "x")
	link.Symlink = true
	p := build(file("skills/audit/SKILL.md", "audit"), link, file(api+skillpack.NotesFile, "a\x00b"))
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/shop-web"), map[string]string{"audit/SKILL.md": "audit"})
	wantArchive(t, archiveFor(t, p, "github.com", "example-org/api"), map[string]string{"audit/SKILL.md": "audit"})
	for _, want := range []string{"The organisation notes of " + shopKey + " are not placed: " + shop + skillpack.NotesFile + " is a link", "The organisation notes of github.com/example-org/api are not placed: " + api + skillpack.NotesFile + " is a binary file"} {
		if !strings.Contains(p.Problem, want) {
			t.Errorf("problem %q lacks %q", p.Problem, want)
		}
	}
}
