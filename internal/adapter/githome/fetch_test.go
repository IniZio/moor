package githome_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/skillpack"
)

const repoPath = "example-org/team-home"

func commit(t *testing.T, s *githometest.Server, branch string, files map[string]string) string {
	t.Helper()
	hash, err := s.Commit(branch, files)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestFetchReadsTheSpecsOfTheDefaultBranchTip(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	want := commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: a\n", "tasks/b.yaml": "name: b\n", "README.md": "x"})

	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Commit != want || snap.Branch != "main" {
		t.Fatalf("snapshot %s on %s, want %s on main", snap.Commit, snap.Branch, want)
	}
	got, err := fs.ReadFile(snap.Files, "tasks/a.yaml")
	if err != nil || string(got) != "name: a\n" {
		t.Fatalf("tasks/a.yaml = %q, %v", got, err)
	}
	if _, err := fs.Stat(snap.Files, "README.md"); err == nil {
		t.Fatal("a file outside tasks/ was kept")
	}
	for _, r := range srv.Requests() {
		if r.User != "x-access-token" || r.Password != "tok" {
			t.Fatalf("request %s came with %q:%q", r.Path, r.User, r.Password)
		}
	}
}

func TestTipReadsTheHeadOfTheDefaultOrNamedBranch(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	main := commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: main\n"})
	release := commit(t, srv, "release", map[string]string{"tasks/a.yaml": "name: release\n"})
	remote := githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"}
	for branch, want := range map[string]string{"": main, "release": release} {
		remote.Branch = branch
		if got, err := githome.Tip(context.Background(), remote); err != nil || got != want {
			t.Errorf("the tip of branch %q is %s, %v, want %s", branch, got, err, want)
		}
	}
	remote.Branch = "gone"
	if got, err := githome.Tip(context.Background(), remote); err == nil || !strings.Contains(err.Error(), "refs/heads/gone") {
		t.Errorf("the tip of a branch that is not there: %q, %v", got, err)
	}
}

func TestFetchFollowsTheNamedBranch(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: main\n"})
	want := commit(t, srv, "release", map[string]string{"tasks/a.yaml": "name: release\n"})

	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Branch: "release", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := fs.ReadFile(snap.Files, "tasks/a.yaml")
	if snap.Commit != want || snap.Branch != "release" || string(got) != "name: release\n" {
		t.Fatalf("got %s on %s with %q", snap.Commit, snap.Branch, got)
	}
}

func TestFetchByCommitReadsThatCommitAfterNewerOnesAndRefusesAnUnknownOne(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	want := commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: old\n"})
	for _, text := range []string{"one", "two", "three", "four", "five"} {
		commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: " + text + "\n"})
	}
	url := srv.URL() + "/" + repoPath + ".git"
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: url, Commit: want, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(snap.Files, "tasks/a.yaml")
	if snap.Commit != want || err != nil || string(got) != "name: old\n" {
		t.Fatalf("snapshot %s with %q %v, want %s with the old spec", snap.Commit, got, err, want)
	}
	if _, err := githome.Fetch(context.Background(), githome.Remote{URL: url, Commit: strings.Repeat("ab", 20), Token: "tok"}); err == nil {
		t.Fatal("an unknown commit was fetched")
	}
}

func TestFetchWithoutATasksFolderHoldsNoFiles(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	commit(t, srv, "main", map[string]string{"README.md": "x"})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := fs.ReadDir(snap.Files, ".")
	if len(entries) != 0 {
		t.Fatalf("entries %v", entries)
	}
}

func TestFetchFailsPlainlyAndNeverNamesTheToken(t *testing.T) {
	srv := githometest.New(t, repoPath, "right-token")
	commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: a\n"})
	remote := githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "wrong-token"}

	_, err := githome.Fetch(context.Background(), remote)
	if err == nil || strings.Contains(err.Error(), "wrong-token") {
		t.Fatalf("a wrong token gave %v", err)
	}
	srv.Fail(1)
	remote.Token = "right-token"
	if _, err := githome.Fetch(context.Background(), remote); err == nil {
		t.Fatal("a server error was not reported")
	}
	if _, err := githome.Fetch(context.Background(), remote); err != nil {
		t.Fatalf("after the failure: %v", err)
	}
}

func TestFetchReadsTheSkillsAtTheSameCommitAsTheSpecs(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	want := commit(t, srv, "main", map[string]string{
		"tasks/a.yaml": "name: a\n", "skills/audit/SKILL.md": "audit\n", "skills/audit/notes/why.md": "why\n", "skills/deploy/SKILL.md": "deploy\n",
		"skills/skills.lock": "pins\n", "repos/x/SKILL.md": "not a team skill\n",
	})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Commit != want || strings.Join(snap.Skills.Names, ",") != "audit,deploy" || snap.Skills.Problem != "" || len(snap.Skills.Archive) == 0 {
		t.Fatalf("commit %s, skills %v, problem %q", snap.Commit, snap.Skills.Names, snap.Skills.Problem)
	}
	if _, err := fs.Stat(snap.Files, "skills"); err == nil {
		t.Error("skills/ was kept among the spec files")
	}
}

func TestFetchReadsTheSkillsAndSetupLineOfARepositoryAtTheSameCommit(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	commit(t, srv, "main", map[string]string{
		"tasks/a.yaml": "name: a\n", "skills/audit/SKILL.md": "audit\n",
		"repos/github.com/example-org/shop-web/run-locally/SKILL.md": "shop notes\n", "repos/github.com/example-org/shop-web/run-locally/seed.sh": "echo seed\n",
		"repos/github.com/example-org/shop-web/seed-data/SKILL.md": "seed data\n",
		"repos/github.com/example-org/shop-web/setup":              "make setup\n", "repos/github.com/example-org/shop-web/patches/a.patch": "diff\n",
	})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := snap.Skills.ArchiveFor("github.com", "example-org/shop-web")
	if err != nil {
		t.Fatal(err)
	}
	got := untar(t, archive)
	if got["run-locally/SKILL.md"] != "shop notes\n" || got["run-locally/seed.sh"] != "echo seed\n" || got["seed-data/SKILL.md"] != "seed data\n" || got["audit/SKILL.md"] != "audit\n" || got[".repository-skills"] != "run-locally\nseed-data\n" || len(got) != 5 {
		t.Errorf("the shop's desk got %v", got)
	}
	if snap.Skills.Problem != "" {
		t.Errorf("problem %q", snap.Skills.Problem)
	}
	if other, _ := snap.Skills.ArchiveFor("github.com", "example-org/api"); string(other) != string(snap.Skills.Archive) {
		t.Error("a repository with no skills got more than the team skills")
	}
}

func TestFetchRefusesSkillsOverTheLimitsAndStillReadsTheSpecs(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	commit(t, srv, "main", map[string]string{
		"tasks/a.yaml": "name: a\n", "skills/audit/SKILL.md": "audit\n", "skills/audit/dump.txt": strings.Repeat("x", 600<<10),
	})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.ReadFile(snap.Files, "tasks/a.yaml"); string(got) != "name: a\n" {
		t.Errorf("the spec = %q", got)
	}
	if len(snap.Skills.Names) != 0 || !strings.Contains(snap.Skills.Problem, "skills/audit/dump.txt is 600 KiB, over the cap of 512 KiB for one file") {
		t.Errorf("skills %v, problem %q", snap.Skills.Names, snap.Skills.Problem)
	}
}

func TestFetchKeepsTheLockFileOfTheHomeCommit(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: a\n", skillpack.LockFile: "skills: []\n"})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil || string(snap.Lock) != "skills: []\n" {
		t.Fatalf("lock %q, %v", snap.Lock, err)
	}
}

const sharedPath = "example-org/shared-skills"

func pinOf(hash, dir, name string) skillpack.Pin {
	return skillpack.Pin{Repo: "github.com/" + sharedPath, Commit: hash, Path: dir, Name: name}
}

func TestFetchSkillReadsThePinnedFolderAtItsCommitNotTheTip(t *testing.T) {
	home := githometest.New(t, repoPath, "home-tok")
	shared := home.Add(sharedPath, "shared-tok")
	pinned := commit(t, shared, "main", map[string]string{"security/check-cve/SKILL.md": "old\n", "security/check-cve/run.sh": "x\n", "security/other/SKILL.md": "o\n"})
	commit(t, shared, "main", map[string]string{"security/check-cve/SKILL.md": "new\n"})
	remote := githome.Remote{URL: shared.URL() + "/" + sharedPath + ".git", Token: "shared-tok"}

	p, err := githome.FetchSkill(context.Background(), remote, pinOf(pinned, "security/check-cve", "cve"))
	if err != nil || p.Problem != "" || strings.Join(p.Names, ",") != "cve" {
		t.Fatalf("pack %+v, %v", p, err)
	}
	if got := untar(t, p.Archive); len(got) != 2 || got["cve/SKILL.md"] != "old\n" || got["cve/run.sh"] != "x\n" {
		t.Errorf("archive %v, want the pinned commit's folder as cve", got)
	}
	for _, r := range shared.Requests() {
		if r.Password != "shared-tok" {
			t.Fatalf("request %s came with %q", r.Path, r.Password)
		}
	}
	if _, err := githome.FetchSkill(context.Background(), githome.Remote{URL: remote.URL, Token: "home-tok"}, pinOf(pinned, "security/check-cve", "cve")); err == nil {
		t.Error("the home's token read the other repository")
	}
}

func TestFetchSkillSaysWhyAPinIsNotASkill(t *testing.T) {
	srv := githometest.New(t, sharedPath, "tok")
	hash := commit(t, srv, "main", map[string]string{"a/SKILL.md": "a\n", "b/readme.md": "b\n", "c/SKILL.md": "c\n", "c/big.txt": strings.Repeat("x", 600<<10)})
	remote := githome.Remote{URL: srv.URL() + "/" + sharedPath + ".git", Token: "tok"}
	tests := map[string]struct {
		pin  skillpack.Pin
		want string
	}{
		"no such folder":      {pinOf(hash, "gone", "gone"), "gone is not a folder at that commit"},
		"no SKILL.md":         {pinOf(hash, "b", "b"), "b has no SKILL.md"},
		"a file over the cap": {pinOf(hash, "c", "c"), "c/big.txt is 600 KiB, over the cap of 512 KiB for one file"},
	}
	for name, tc := range tests {
		p, err := githome.FetchSkill(context.Background(), remote, tc.pin)
		if err != nil || len(p.Names) != 0 || !strings.HasPrefix(p.Problem, "The pinned skill "+tc.pin.String()+" is not placed: ") || !strings.Contains(p.Problem, tc.want) {
			t.Errorf("%s: %+v, %v, want a problem that says %q", name, p, err, tc.want)
		}
	}
	if _, err := githome.FetchSkill(context.Background(), remote, pinOf(strings.Repeat("f", 40), "a", "a")); err == nil {
		t.Error("a commit the repository does not have was fetched")
	}
}

func untar(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		out[h.Name] = string(body)
	}
}

func TestFetchCarriesARepositorysTeamNotesToItsOwnTasksAndLintsThemAsFacts(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	notes := "- Subjects read [WP-n] area: what. <!-- from: task/7, kind: repo -->\n"
	commit(t, srv, "main", map[string]string{
		"tasks/a.yaml": "name: a\n", "skills/audit/SKILL.md": "audit\n", "repos/github.com/example-org/shop-web/AGENTS.md": notes,
	})
	snap, err := githome.Fetch(context.Background(), githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := snap.Skills.ArchiveFor("github.com", "example-org/shop-web")
	if err != nil {
		t.Fatal(err)
	}
	if got := untar(t, archive); got[skillpack.TeamNotesFile] != notes || got["audit/SKILL.md"] != "audit\n" || len(got) != 2 {
		t.Errorf("the shop's desk got %v", got)
	}
	if other, _ := snap.Skills.ArchiveFor("github.com", "example-org/api"); string(other) != string(snap.Skills.Archive) {
		t.Error("another repository's desk got the shop's notes")
	}
	if got, _ := fs.ReadFile(snap.Files, "repos/github.com/example-org/shop-web/AGENTS.md"); string(got) != notes {
		t.Errorf("the facts lint would read %q", got)
	}
}
