package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
)

const sharedPath = "example-org/shared-skills"

var sharedRepo = domain.Repo{Host: "github.com", Path: sharedPath}

func lockOf(entries ...string) string { return "skills:\n" + strings.Join(entries, "") }

func pinEntry(repo, commit, path string) string {
	return "  - repository: github.com/" + repo + "\n    commit: " + commit + "\n    path: " + path + "\n"
}

// skillsNow is the replica's newest skills, none before its first fetch.
func skillsNow(h *homeRepo) skillpack.Pack {
	set, _ := h.SkillsAt("")
	return set.Pack
}

func (r *homeRig) sharedRequests() int {
	n := 0
	for _, q := range r.git.Requests() {
		if strings.HasPrefix(q.Path, "/"+sharedPath+".git") {
			n++
		}
	}
	return n
}

func TestAPinnedSkillJoinsTheHomesAtItsCommitWithATokenForItsRepositoryAndIsFetchedOnce(t *testing.T) {
	r := newHomeRig(t)
	r.allow = []domain.Repo{sharedRepo}
	shared := r.git.Add(sharedPath, homeToken)
	pinned, err := shared.Commit("main", map[string]string{"security/check-cve/SKILL.md": "pinned\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shared.Commit("main", map[string]string{"security/check-cve/SKILL.md": "tip\n"}); err != nil {
		t.Fatal(err)
	}
	lock := lockOf(pinEntry(sharedPath, pinned, "security/check-cve"))
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), "skills/notes/SKILL.md": "notes\n", skillpack.LockFile: lock})
	h := r.replica("", time.Hour)
	eventually(t, "the pinned skill", func() bool { return strings.Join(skillsNow(h).Names, ",") == "check-cve,notes" })
	if files := unpack(t, string(skillsNow(h).Archive)); files["check-cve/SKILL.md"] != "pinned\n" {
		t.Errorf("the pinned skill holds %q, want the pinned commit's bytes", files["check-cve/SKILL.md"])
	}
	if p := skillsNow(h).Problem; p != "" {
		t.Errorf("problem %q", p)
	}
	r.mu.Lock()
	asked := append([]domain.Repo(nil), r.tokens...)
	r.mu.Unlock()
	if len(asked) != 2 || asked[0] != homeRepoName || asked[1] != sharedRepo {
		t.Errorf("tokens were asked for %v, want the home's then the pinned repository's", asked)
	}

	fetched := r.sharedRequests()
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), "tasks/b.yaml": spec("beta"), skillpack.LockFile: lock})
	h.refreshSoon()
	eventually(t, "the next home commit", hasSpecs(t, h, "alpha", "beta"))
	eventually(t, "the fetch to end", idle(h))
	if got := r.sharedRequests(); got != fetched {
		t.Errorf("the pinned repository was asked %d more times for a commit already fetched", got-fetched)
	}
	if names := skillsNow(h).Names; strings.Join(names, ",") != "check-cve" {
		t.Errorf("names %v at the next home commit", names)
	}
}

// badPins is a replica whose home's lock has a good pin, one whose name the home's own folder has, one at a commit
// the repository lacks, one at a branch and one with a name no harness reads. It gives the good pin's commit.
func badPins(t *testing.T) (*homeRig, *homeRepo, string) {
	t.Helper()
	r := newHomeRig(t)
	shared := r.git.Add(sharedPath, homeToken)
	pinned, err := shared.Commit("main", map[string]string{"a/SKILL.md": "a\n", "notes/SKILL.md": "pinned notes\n"})
	if err != nil {
		t.Fatal(err)
	}
	r.commit("main", map[string]string{
		"tasks/a.yaml": spec("alpha"), "skills/notes/SKILL.md": "home notes\n",
		skillpack.LockFile: lockOf(
			pinEntry(sharedPath, pinned, "a"), pinEntry(sharedPath, pinned, "notes"),
			pinEntry(sharedPath, strings.Repeat("f", 40), "gone"), pinEntry(sharedPath, "main", "branch"),
			pinEntry(sharedPath, pinned, "Bad_Name"),
		),
	})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", func() bool { return skillsNow(h).Names != nil })
	return r, h, pinned
}

func problemLacks(t *testing.T, problem string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(problem, w) {
			t.Errorf("problem %q lacks %q", problem, w)
		}
	}
}

func TestAPinOfARepositoryNotAllowedIsRefusedUntilItIsAllowed(t *testing.T) {
	r, h, pinned := badPins(t)
	p := skillsNow(h)
	if strings.Join(p.Names, ",") != "notes" {
		t.Fatalf("names %v, want the home's own only while the repository is not allowed", p.Names)
	}
	problemLacks(t, p.Problem,
		"The pinned skill a from github.com/"+sharedPath+" at "+pinned[:7]+" is not placed: "+sharedPath+" is not in the settings' allowed repositories.",
		"A pinned skill is not placed: "+skillpack.LockFile+" entry 4: commit must be a full 40-character commit hash")

	r.mu.Lock()
	r.allow = []domain.Repo{sharedRepo}
	r.mu.Unlock()
	h.refreshSoon()
	eventually(t, "the allowed pin", func() bool { return strings.Join(skillsNow(h).Names, ",") == "a,notes" })
}

func TestABadPinIsShownWhereSkillProblemsAreAndTheOthersArePlaced(t *testing.T) {
	r, h, pinned := badPins(t)
	r.mu.Lock()
	r.allow = []domain.Repo{sharedRepo}
	r.mu.Unlock()
	h.refreshSoon()
	eventually(t, "the allowed pin", func() bool { return strings.Join(skillsNow(h).Names, ",") == "a,notes" })
	p := skillsNow(h)
	if files := unpack(t, string(p.Archive)); files["notes/SKILL.md"] != "home notes\n" {
		t.Errorf("notes holds %q, want the home's own folder", files["notes/SKILL.md"])
	}
	problemLacks(t, p.Problem, "The pinned skill notes from github.com/"+sharedPath+" at "+pinned[:7]+" is not placed: skills/notes in the home has its name.", "The pinned skill gone from", "could not be fetched",
		"The pinned skill Bad_Name from github.com/"+sharedPath)
	files, err := h.TaskSpecs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	shown := slices.ContainsFunc(files, func(f domain.SpecFile) bool {
		return f.File == skillsNotice && strings.Contains(f.Problem, "The pinned skill gone from")
	})
	if !shown {
		t.Errorf("the Tasks screen entries %+v do not show the failing pin", files)
	}
}

func TestATaskGetsTheSkillsItsHomeLockPinsFromAnAllowedRepository(t *testing.T) {
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, "fake-token-4242")
	shared := git.Add(sharedPath, "fake-token-4242")
	pinned, err := shared.Commit("main", map[string]string{"security/check-cve/SKILL.md": "check the CVE\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git.Commit("main", map[string]string{
		"tasks/pr-evidence.yaml": evidenceSpec, "skills/deploy-notes/SKILL.md": deploySkill,
		skillpack.LockFile: lockOf(pinEntry(sharedPath, pinned, "security/check-cve"), pinEntry("example-org/other-skills", pinned, "a")),
	}); err != nil {
		t.Fatal(err)
	}
	a := newApp(t, func(c *config) { c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()} })
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	doc := strings.Replace(appDoc(fake.URL(), key), "  - example-org/shop-web\n", "  - example-org/shop-web\n  - "+sharedPath+"\n", 1)
	a.do(put("Mia", 0, doc)).has(t, http.StatusOK)
	a.do(signed("push", "d-0", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the pinned skill's problem", func() bool {
		return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, "example-org/other-skills is not in the settings' allowed repositories")
	})

	a.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)
	got := a.do(skillsReq("1", a.taskToken("1")))
	got.has(t, http.StatusOK)
	want := map[string]string{"check-cve/SKILL.md": "check the CVE\n", "deploy-notes/SKILL.md": deploySkill}
	if files := unpack(t, got.body); !equalFiles(files, want) {
		t.Fatalf("the desk got %v, want %v", files, want)
	}
}

func TestAFolderHomeSaysItsLockIsNotFollowedAndPlacesItsOwnSkills(t *testing.T) {
	home := writeHome(t, map[string]string{
		"tasks/a.yaml": spec("alpha"), "skills/deploy-notes/SKILL.md": deploySkill,
		skillpack.LockFile: lockOf(pinEntry(sharedPath, strings.Repeat("a", 40), "check-cve")),
	})
	a := newApp(t, withHome(home))
	a.withRepos()
	id := runningPlain(t, a, "")
	if files := unpack(t, a.do(skillsReq(id, a.taskToken(id))).body); !equalFiles(files, map[string]string{"deploy-notes/SKILL.md": deploySkill}) {
		t.Errorf("the desk got %v", files)
	}
	a.do(get("Mia", "/api/task-specs")).has(t, http.StatusOK, skillpack.LockFile+" is read only from a home that PORTAL_HOME_REPO names")
}
