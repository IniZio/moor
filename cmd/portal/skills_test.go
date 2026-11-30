package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// unpack reads a skills archive as the desk's tar does.
func unpack(t *testing.T, archive string) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(strings.NewReader(archive))
	if err != nil {
		t.Fatalf("not a gzip: %v", err)
	}
	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		out[h.Name] = string(data)
	}
}

func skillsReq(id, token string) req {
	r := req{method: http.MethodGet, path: "/internal/tasks/" + id + "/skills"}
	if token != "" {
		r.headers = map[string]string{"Authorization": "Bearer " + token}
	}
	return r
}

const (
	auditSkill  = "---\nname: dependency-audit\ndescription: Audit the dependencies.\n---\nRun the audit and list what is outdated.\n"
	deploySkill = "---\nname: deploy-notes\ndescription: Write deploy notes.\n---\nWrite them in plain words.\n"
)

func TestATaskGetsTheSkillsOfItsHomeCommitAndALaterPushDoesNotChangeThem(t *testing.T) {
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, "fake-token-4242")
	first := map[string]string{
		"tasks/pr-evidence.yaml": evidenceSpec, "skills/dependency-audit/SKILL.md": auditSkill,
		"skills/dependency-audit/scripts/list.sh": "echo outdated\n", "skills/deploy-notes/SKILL.md": deploySkill,
		"skills/skills.lock": "pins live here\n",
	}
	if _, err := git.Commit("main", first); err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	a := newApp(t, func(c *config) { c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()} })
	a.do(put("Mia", 0, appDoc(fake.URL(), key))).has(t, http.StatusOK)
	a.do(signed("push", "d-0", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the spec", func() bool { return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"PR evidence"`) })

	a.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)
	got := a.do(skillsReq("1", a.taskToken("1")))
	got.has(t, http.StatusOK)
	want := map[string]string{
		"dependency-audit/SKILL.md": auditSkill, "dependency-audit/scripts/list.sh": "echo outdated\n", "deploy-notes/SKILL.md": deploySkill,
	}
	if files := unpack(t, got.body); !equalFiles(files, want) {
		t.Fatalf("the desk got %v, want %v", files, want)
	}

	changed := strings.Replace(auditSkill, "outdated", "OUTDATED", 1)
	second := map[string]string{"tasks/pr-evidence.yaml": evidenceSpec, "tasks/b.yaml": spec("beta"), "skills/dependency-audit/SKILL.md": changed}
	if _, err := git.Commit("main", second); err != nil {
		t.Fatal(err)
	}
	a.do(signed("push", "d-2", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the pushed spec", func() bool { return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"beta"`) })

	if again := a.do(skillsReq("1", a.taskToken("1"))); again.body != got.body {
		t.Errorf("the running task's skills changed after a push to the home: %v", unpack(t, again.body))
	}
	a.do(signed("pull_request", "d-3", prBody("synchronize", "6a1f0c2d9e88", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)
	next := unpack(t, a.do(skillsReq("2", a.taskToken("2"))).body)
	if !equalFiles(next, map[string]string{"dependency-audit/SKILL.md": changed}) {
		t.Errorf("the next task got %v", next)
	}
}

func equalFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestOnlyTheTasksOwnTokenFetchesItsSkills(t *testing.T) {
	a := newApp(t, withHome(writeHome(t, map[string]string{"skills/deploy-notes/SKILL.md": deploySkill})))
	a.withRepos()
	mine, other := runningPlain(t, a, ""), runningPlain(t, a, "")
	for name, token := range map[string]string{
		"no token": "", "a made-up token": "task.AAAA", "the desk proxy's token": newTokens(a.key).mint(domain.TaskID(mine), domain.DeskProxy),
		"another task's token": a.taskToken(other),
	} {
		if got := a.do(skillsReq(mine, token)); got.code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, got.code)
		}
	}
	if got := a.do(req{method: http.MethodGet, path: "/internal/tasks/" + mine + "/skills", person: "Mia"}); got.code != http.StatusUnauthorized {
		t.Errorf("a person with no token: status %d, want 401", got.code)
	}
	a.do(skillsReq(mine, a.taskToken(mine))).has(t, http.StatusOK)
}

func TestAHomeWithNoSkillsPlacesNothing(t *testing.T) {
	for name, opts := range map[string][]func(*config){
		"no home":                   nil,
		"a home of tasks":           {withHome(writeHome(t, map[string]string{"tasks/a.yaml": spec("alpha"), "skills/skills.lock": "pins\n"}))},
		"a folder with no SKILL.md": {withHome(writeHome(t, map[string]string{"skills/notes/readme.md": "x"}))},
	} {
		a := newApp(t, opts...)
		a.withRepos()
		id := runningPlain(t, a, "")
		if got := a.do(skillsReq(id, a.taskToken(id))); got.code != http.StatusNoContent || got.body != "" {
			t.Errorf("%s: status %d with %d bytes, want 204 and none", name, got.code, len(got.body))
		}
	}
}

func TestSkillsOverTheLimitsAreRefusedWithTheReasonOnTheTasksScreen(t *testing.T) {
	home := writeHome(t, map[string]string{
		"tasks/a.yaml": spec("alpha"), "skills/ok/SKILL.md": deploySkill,
		"skills/big/SKILL.md": deploySkill, "skills/big/dump.txt": strings.Repeat("x", skillpack.MaxFileBytes+1),
	})
	a := newApp(t, withHome(home))
	a.withRepos()
	id := runningPlain(t, a, "")
	a.do(skillsReq(id, a.taskToken(id))).has(t, http.StatusNoContent)
	specs := a.do(get("Mia", "/api/task-specs"))
	specs.has(t, http.StatusOK, `"file":"team home skills"`, "skills/big/dump.txt is 513 KiB", "over the cap of 512 KiB for one file", `"name":"alpha"`)
	a.do(get("Mia", "/tasks?spec=team+home+skills")).has(t, http.StatusOK, "skills/big/dump.txt is 513 KiB")
}

// noteSource is a home that no longer holds the commit asked for.
type noteSource struct{}

func (noteSource) Unplaced(context.Context, domain.Commit) (string, error) { return "", nil }

func (noteSource) SkillsAt(domain.Commit) (skillSet, error) {
	b := skillpack.NewBuilder()
	b.Add(skillpack.File{Path: "skills/s/SKILL.md", Size: 1, Read: func() ([]byte, error) { return []byte("x"), nil }})
	return skillSet{Pack: b.Pack(), Commit: "9d8c7b6a5f4e3d2c1b0a"}, nil
}

func TestATaskWhoseHomeCommitIsNoLongerHeldGetsTheNewestSkillsAndSaysSo(t *testing.T) {
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	svc, db := a.tasks()
	s := newSkills(config{secretKey: a.key}, db, svc, noteSource{})
	cur, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	if archive, err := s.Skills(context.Background(), cur.ID, a.taskToken(id)); err != nil || len(archive) == 0 {
		t.Fatalf("skills: %d bytes, %v", len(archive), err)
	}
	if _, err := s.Skills(context.Background(), cur.ID, a.taskToken(id)); err != nil {
		t.Fatal(err)
	}
	var notes int
	rows, err := db.EventsAfter(context.Background(), cur.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Kind == domain.KindNote && strings.Contains(string(r.Data), domain.PhaseSkills+": the home commit") && strings.Contains(string(r.Data), "so the skills are those of 9d8c7b6") {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("%d skills notes, want one", notes)
	}
}

const shopNotes = "---\nname: shop-web\ndescription: Verify the shop.\n---\nStart it with make dev and sign in as ana.\n"

// runningOn starts a task of the person on the repository and brings it up, as runningPlain does on shop-web.
func runningOn(t *testing.T, a *app, repo domain.Repo) string {
	t.Helper()
	svc, db := a.tasks()
	id, err := db.NextTaskID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: repo, Prompt: "Fix the checkout", By: "Mia"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := svc.Report(context.Background(), id, r); err != nil {
			t.Fatal(err)
		}
	}
	return string(id)
}

func TestATaskGetsTheSkillsOfItsOwnRepositoryBesideTheTeamSkillsAndNoOthers(t *testing.T) {
	home := writeHome(t, map[string]string{
		"skills/dependency-audit/SKILL.md":                           auditSkill,
		"repos/github.com/example-org/shop-web/run-locally/SKILL.md": shopNotes, "repos/github.com/example-org/shop-web/run-locally/seed.sh": "echo seed\n",
		"repos/github.com/example-org/shop-web/seed-data/SKILL.md": "seed data\n",
		"repos/github.com/example-org/shop-web/setup":              "make setup\n", "repos/github.com/example-org/shop-web/patches/a.patch": "diff\n",
		"repos/github.com/example-org/api/smoke/SKILL.md": "api smoke\n",
	})
	a := newApp(t, withHome(home))
	a.do(put("Mia", 0, "repositories:\n  - example-org/shop-web\n  - example-org/api\n  - example-org/blog\n")).has(t, http.StatusOK)
	api, blog := domain.Repo{Host: "github.com", Path: "example-org/api"}, domain.Repo{Host: "github.com", Path: "example-org/blog"}
	for name, c := range map[string]struct {
		repo domain.Repo
		want map[string]string
	}{
		"shop-web": {shopWeb, map[string]string{
			"dependency-audit/SKILL.md": auditSkill, "run-locally/SKILL.md": shopNotes, "run-locally/seed.sh": "echo seed\n",
			"seed-data/SKILL.md": "seed data\n", skillpack.RepositorySkillsFile: "run-locally\nseed-data\n",
		}},
		"api":  {api, map[string]string{"dependency-audit/SKILL.md": auditSkill, "smoke/SKILL.md": "api smoke\n", skillpack.RepositorySkillsFile: "smoke\n"}},
		"blog": {blog, map[string]string{"dependency-audit/SKILL.md": auditSkill}},
	} {
		id := runningOn(t, a, c.repo)
		got := a.do(skillsReq(id, a.taskToken(id)))
		got.has(t, http.StatusOK)
		if files := unpack(t, got.body); !equalFiles(files, c.want) {
			t.Errorf("%s: the desk got %v, want %v", name, files, c.want)
		}
	}
}

func TestARepositoryWithOnlyItsOwnSkillsGetsThemAndOneWithNoneGetsNothing(t *testing.T) {
	a := newApp(t, withHome(writeHome(t, map[string]string{"repos/github.com/example-org/shop-web/run-locally/SKILL.md": shopNotes})))
	a.do(put("Mia", 0, "repositories:\n  - example-org/shop-web\n  - example-org/blog\n")).has(t, http.StatusOK)
	id := runningOn(t, a, shopWeb)
	if files := unpack(t, a.do(skillsReq(id, a.taskToken(id))).body); !equalFiles(files, map[string]string{"run-locally/SKILL.md": shopNotes, skillpack.RepositorySkillsFile: "run-locally\n"}) {
		t.Errorf("the desk got %v", files)
	}
	blog := runningOn(t, a, domain.Repo{Host: "github.com", Path: "example-org/blog"})
	if got := a.do(skillsReq(blog, a.taskToken(blog))); got.code != http.StatusNoContent {
		t.Errorf("a repository with no skills: status %d, want 204", got.code)
	}
}

func TestARepositorySkillProblemShowsOnTheTasksScreenAndKeepsItsOtherSkillsAndTheTeamSkills(t *testing.T) {
	a := newApp(t, withHome(writeHome(t, map[string]string{
		"tasks/a.yaml": spec("alpha"), "skills/ok/SKILL.md": deploySkill,
		"repos/github.com/example-org/shop-web/run-locally/SKILL.md": shopNotes,
		"repos/github.com/example-org/shop-web/run-locally/dump.txt": strings.Repeat("x", skillpack.MaxFileBytes+1),
		"repos/github.com/example-org/shop-web/seed-data/SKILL.md":   "seed data\n",
	})))
	a.withRepos()
	id := runningOn(t, a, shopWeb)
	want := map[string]string{"ok/SKILL.md": deploySkill, "seed-data/SKILL.md": "seed data\n", skillpack.RepositorySkillsFile: "seed-data\n"}
	if files := unpack(t, a.do(skillsReq(id, a.taskToken(id))).body); !equalFiles(files, want) {
		t.Errorf("the desk got %v, want %v", files, want)
	}
	a.do(get("Mia", "/api/task-specs")).has(t, http.StatusOK, `"file":"team home skills"`, "The skill run-locally of github.com/example-org/shop-web is not placed", "dump.txt is 513 KiB")
}

func TestASkillFileDirectlyInARepositorysFolderShowsOnTheTasksScreenAsAProblemToMove(t *testing.T) {
	a := newApp(t, withHome(writeHome(t, map[string]string{
		"tasks/a.yaml": spec("alpha"), "repos/github.com/example-org/shop-web/SKILL.md": shopNotes,
	})))
	a.withRepos()
	id := runningOn(t, a, shopWeb)
	if got := a.do(skillsReq(id, a.taskToken(id))); got.code != http.StatusNoContent {
		t.Errorf("a loose SKILL.md was placed: status %d", got.code)
	}
	a.do(get("Mia", "/api/task-specs")).has(t, http.StatusOK, `"file":"team home skills"`, "SKILL.md is no longer read", "move it into a folder")
}

func TestATaskOfAFetchedHomeGetsItsRepositorysSkillsAtItsHomeCommit(t *testing.T) {
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, "fake-token-4242")
	if _, err := git.Commit("main", map[string]string{
		"tasks/pr-evidence.yaml": evidenceSpec, "repos/github.com/example-org/shop-web/run-locally/SKILL.md": shopNotes,
	}); err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	a := newApp(t, func(c *config) { c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()} })
	a.do(put("Mia", 0, appDoc(fake.URL(), key))).has(t, http.StatusOK)
	a.do(signed("push", "d-0", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the spec", func() bool { return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"PR evidence"`) })
	a.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)

	changed := strings.Replace(shopNotes, "make dev", "make run", 1)
	if _, err := git.Commit("main", map[string]string{
		"tasks/pr-evidence.yaml": evidenceSpec, "tasks/b.yaml": spec("beta"), "repos/github.com/example-org/shop-web/run-locally/SKILL.md": changed,
	}); err != nil {
		t.Fatal(err)
	}
	a.do(signed("push", "d-2", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the pushed spec", func() bool { return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"beta"`) })
	a.do(signed("pull_request", "d-3", prBody("synchronize", "6a1f0c2d9e88", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)

	for id, want := range map[string]string{"1": shopNotes, "2": changed} {
		if files := unpack(t, a.do(skillsReq(id, a.taskToken(id))).body); !equalFiles(files, map[string]string{"run-locally/SKILL.md": want, skillpack.RepositorySkillsFile: "run-locally\n"}) {
			t.Errorf("task %s got %v, want its home commit's skills", id, files)
		}
	}
}
