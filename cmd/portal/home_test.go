package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/domain"
)

func silentLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

const (
	homePath  = "example-org/team-home"
	homeToken = "read-token"
)

var homeRepoName = domain.Repo{Host: "github.com", Path: homePath}

// homeRig is a organisation home on a git server and the replicas that fetch it.
type homeRig struct {
	t      *testing.T
	git    *githometest.Server
	mu     sync.Mutex
	tokens []domain.Repo
	noApp  bool
}

func newHomeRig(t *testing.T) *homeRig {
	t.Helper()
	return &homeRig{t: t, git: githometest.New(t, homePath, homeToken)}
}

func (r *homeRig) commit(branch string, files map[string]string) string {
	r.t.Helper()
	hash, err := r.git.Commit(branch, files)
	if err != nil {
		r.t.Fatal(err)
	}
	return hash
}

func (r *homeRig) token(_ context.Context, repo domain.Repo) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tokens = append(r.tokens, repo)
	if r.noApp {
		return "", errNoApp
	}
	return homeToken, nil
}

// replica starts a replica that fetches the home on branch and again every interval.
func (r *homeRig) replica(branch string, interval time.Duration) *homeRepo {
	r.t.Helper()
	h := &homeRepo{
		repo: homeRepoName, branch: branch, gitBase: r.git.URL(), token: r.token,
		fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: silentLog(),
	}
	h.start(context.Background(), interval)
	r.t.Cleanup(h.close)
	return h
}

// skillNames are the skills a task with no home commit gets, with the problem the screens show about the home.
func skillNames(t *testing.T, h *homeRepo) (names []string, problem string) {
	t.Helper()
	files, err := h.TaskSpecs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.File == homeNotice {
			problem = f.Problem
		}
	}
	if set, err := h.SkillsAt(context.Background(), ""); err == nil {
		names = set.Pack.Names
	}
	return names, problem
}

func hasSkills(t *testing.T, h *homeRepo, want ...string) func() bool {
	return func() bool {
		got, _ := skillNames(t, h)
		return strings.Join(got, ",") == strings.Join(want, ",")
	}
}

// fetchedAt is true once a task with no home commit gets the skills of commit.
func fetchedAt(h *homeRepo, commit string) func() bool {
	return func() bool {
		set, err := h.SkillsAt(context.Background(), "")
		return err == nil && set.Commit == domain.Commit(commit)
	}
}

func idle(h *homeRepo) func() bool {
	return func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return !h.working
	}
}

func spec(name string) string {
	return "name: " + name + "\non:\n  workflow_dispatch:\nprompt: p\n"
}

// teamSkills is a home that holds a organisation skill of each name.
func teamSkills(names ...string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		out["skills/"+n+"/SKILL.md"] = "---\nname: " + n + "\ndescription: " + n + ".\n---\nDo " + n + ".\n"
	}
	return out
}

func TestTheHomeIsFetchedAtStartWithItsCommitOnItsSkills(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	want := r.commit("main", teamSkills("alpha", "beta"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha", "beta"))

	if set, _ := h.SkillsAt(context.Background(), ""); set.Commit != domain.Commit(want) {
		t.Errorf("the skills are at %q, want %s", set.Commit, want)
	}
	if _, problem := skillNames(t, h); problem != "" {
		t.Errorf("a good fetch shows %q", problem)
	}
	if len(r.tokens) == 0 || r.tokens[0] != homeRepoName {
		t.Errorf("tokens were asked for %v, want only %v", r.tokens, homeRepoName)
	}
}

func TestAPushToTheTrackedBranchShowsTheNewSkillWithoutARestart(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha"))

	next := r.commit("main", teamSkills("alpha", "beta"))
	h.Pushed(homeRepoName, "main")
	eventually(t, "the pushed skill", hasSkills(t, h, "alpha", "beta"))
	if set, _ := h.SkillsAt(context.Background(), ""); set.Commit != domain.Commit(next) {
		t.Errorf("commit %s, want %s", set.Commit, next)
	}
}

func TestEachFetchOfANewHomeCommitAsksForAWarmSweepAndARefetchDoesNot(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha")})
	var mu sync.Mutex
	sweeps := 0
	h := &homeRepo{repo: homeRepoName, gitBase: r.git.URL(), token: r.token, fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: silentLog()}
	h.onChange(func() { mu.Lock(); sweeps++; mu.Unlock() })
	h.start(context.Background(), time.Hour)
	t.Cleanup(h.close)
	count := func() int { mu.Lock(); defer mu.Unlock(); return sweeps }
	eventually(t, "the first fetch", func() bool { return count() == 1 })
	h.Pushed(homeRepoName, "main")
	eventually(t, "the refetch", idle(h))
	if n := count(); n != 1 {
		t.Fatalf("a refetch of the same commit asked for %d sweeps", n)
	}
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), "repos/github.com/example-org/shop-web/setup": "make setup\n"})
	h.Pushed(homeRepoName, "main")
	eventually(t, "the new commit", func() bool { return count() == 2 })
}

func TestAPushToAnotherBranchOrRepositoryIsIgnored(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha"))
	eventually(t, "the worker to rest", idle(h))
	before := len(r.git.Requests())

	r.commit("feature", teamSkills("alpha", "beta"))
	h.Pushed(homeRepoName, "feature")
	h.Pushed(domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, "main")
	time.Sleep(100 * time.Millisecond)
	eventually(t, "the worker to rest", idle(h))
	if got := len(r.git.Requests()); got != before {
		t.Fatalf("%d requests after an ignored push, %d before", got, before)
	}
	if names, _ := skillNames(t, h); len(names) != 1 {
		t.Fatalf("skills %v", names)
	}
}

func TestANamedBranchIsTheOneFollowed(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("on-main"))
	r.commit("release", teamSkills("on-release"))
	h := r.replica("release", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "on-release"))

	r.commit("release", teamSkills("on-release-2"))
	h.Pushed(homeRepoName, "main")
	h.Pushed(homeRepoName, "release")
	eventually(t, "the release push", hasSkills(t, h, "on-release-2"))
}

func TestAFailedFetchKeepsTheLastGoodCopyAndSaysWhy(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	good := r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha"))
	eventually(t, "the worker to rest", idle(h))

	r.commit("main", teamSkills("alpha", "beta"))
	r.git.Fail(1)
	h.Pushed(homeRepoName, "main")
	eventually(t, "the reason", func() bool { _, p := skillNames(t, h); return p != "" })

	names, problem := skillNames(t, h)
	if strings.Join(names, ",") != "alpha" {
		t.Errorf("skills %v after a failed fetch, want the last good copy", names)
	}
	for _, want := range []string{homePath, "500", domain.Commit(good).Short(), "could not be fetched again"} {
		if !strings.Contains(problem, want) {
			t.Errorf("the notice %q lacks %q", problem, want)
		}
	}
	if strings.Contains(problem, homeToken) {
		t.Errorf("the notice names the token: %q", problem)
	}

	h.Pushed(homeRepoName, "main")
	eventually(t, "the next fetch", hasSkills(t, h, "alpha", "beta"))
	if _, problem := skillNames(t, h); problem != "" {
		t.Errorf("a good fetch still shows %q", problem)
	}
}

func TestWithoutAnAppThereAreNoSkillsAndTheReasonIsShown(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	r.noApp = true
	h := r.replica("", 20*time.Millisecond)
	eventually(t, "the reason", func() bool { _, p := skillNames(t, h); return strings.Contains(p, errNoApp.Error()) })
	if names, problem := skillNames(t, h); len(names) != 0 || !strings.Contains(problem, "The skills and AGENTS.md from it are missing") {
		t.Fatalf("specs %v, notice %q", names, problem)
	}
	if len(r.git.Requests()) != 0 {
		t.Fatal("the git server was asked without a token")
	}

	r.mu.Lock()
	r.noApp = false
	r.mu.Unlock()
	eventually(t, "the timer to fetch once an App exists", hasSkills(t, h, "alpha"))
}

func TestInMoorAFailedFirstFetchSaysWhatItAffectsAndThatSavedTasksAreUnaffected(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	r.noApp = true
	h := r.replica("", time.Hour)
	eventually(t, "the reason", func() bool { _, p := skillNames(t, h); return strings.Contains(p, errNoApp.Error()) })
	_, problem := skillNames(t, h)
	if strings.Contains(problem, "no task specs") {
		t.Errorf("the notice says there are no task specs, which saved in moor is false: %q", problem)
	}
	for _, want := range []string{"skills", "AGENTS.md", "Saved tasks are in moor and unaffected"} {
		if !strings.Contains(problem, want) {
			t.Errorf("the notice %q lacks %q", problem, want)
		}
	}
}

func TestInMoorAFailedRefetchSaysWhatItAffectsAndThatSavedTasksAreUnaffected(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	good := r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha"))
	eventually(t, "the worker to rest", idle(h))
	r.commit("main", teamSkills("alpha", "beta"))
	r.git.Fail(1)
	h.Pushed(homeRepoName, "main")
	eventually(t, "the reason", func() bool { _, p := skillNames(t, h); return p != "" })
	_, problem := skillNames(t, h)
	if strings.Contains(problem, "task specs are") {
		t.Errorf("the notice says the task specs are those of a commit, which saved in moor is false: %q", problem)
	}
	for _, want := range []string{domain.Commit(good).Short(), "skills", "AGENTS.md", "Saved tasks are in moor and unaffected"} {
		if !strings.Contains(problem, want) {
			t.Errorf("the notice %q lacks %q", problem, want)
		}
	}
}

func TestTwoReplicasEachConvergeOnTheNewestCommit(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	first, second := r.replica("", 30*time.Millisecond), r.replica("", 30*time.Millisecond)
	eventually(t, "both to fetch", func() bool { return hasSkills(t, first, "alpha")() && hasSkills(t, second, "alpha")() })

	r.commit("main", teamSkills("alpha", "beta"))
	first.Pushed(homeRepoName, "main")
	eventually(t, "the replica told of the push", hasSkills(t, first, "alpha", "beta"))
	eventually(t, "the replica the push missed, by its timer", hasSkills(t, second, "alpha", "beta"))
}

func TestAFailureThatNamesTheTokenIsRedacted(t *testing.T) {
	t.Parallel()
	h := &homeRepo{
		repo: homeRepoName, token: func(context.Context, domain.Repo) (string, error) { return "secret-token", nil },
		fetch: func(context.Context, githome.Remote) (githome.Snapshot, error) {
			return githome.Snapshot{}, errors.New("rejected secret-token")
		},
		log: silentLog(),
	}
	if err := h.refresh(context.Background()); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("error %v", err)
	}
}
