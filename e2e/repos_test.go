package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const twoRepoSpec = `name: two repositories
on:
  workflow_dispatch:
permissions:
  forge:
    ".": [read]
    example-org/shop-lib: [read]
prompt: Look around
`

// twoRepoRun is a task of twoRepoSpec started on shop-app, running in box, and the main commit of each repository.
type twoRepoRun struct {
	pt    *portal
	src   repoSource
	box   string
	id    domain.TaskID
	heads map[string]string
}

func TestASpecGrantsTwoRepositoriesAndRefusesAThirdInFourLines(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	prefix := "moorrl-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	run := startTwoRepoRun(t, dsn, prefix)
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, run.id, domain.Running))

	t.Run("the Box reads both granted repositories", run.readsBoth)
	t.Run("a read of an ungranted private repository gets the four lines naming it", run.refusesSecretLib)
	t.Run("the tasks API lists both repositories with their recorded commits", run.listsBoth)
	_, err = task.New(db, clock{}, standinTasks).Cancel(context.Background(), run.id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(run.id))) == 0 })
}

// startTwoRepoRun starts a portal whose home holds twoRepoSpec and a runner, and runs the spec on shop-app.
func startTwoRepoRun(t *testing.T, dsn, prefix string) twoRepoRun {
	t.Helper()
	dir := t.TempDir()
	src := startSubmodules(t, dir)
	heads := map[string]string{"shop-app": src.head(t, "shop-app"), "shop-lib": src.head(t, "shop-lib")}
	fakeURL, keyFile := fakeGitHub(t, dir, "-repo-token", "ui-kit="+uiKitToken, "-installed", "example-org/shop-app", "-installed", "example-org/ui-kit", "-installed", "example-org/shop-lib", "-installed", "example-org/secret-lib",
		"-submodule", "example-org/shop-app=../ui-kit.git", "-head", "example-org/shop-lib="+heads["shop-lib"])
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "two.yaml"), []byte(twoRepoSpec), 0o644))
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn, env: []string{"PORTAL_HOME_DIR=" + home}}
	runnerBin := build(t, dir, "cmd/runner")
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.readSettings(appSettings(t, fakeURL, keyFile))}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	var out struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	pt.call(t, "POST", "/api/task-specs/two%20repositories/run", map[string]string{"input": "github.com/example-org/shop-app"}, &out)
	return twoRepoRun{pt: pt, src: src, box: prefix + "-" + out.Task.ID + "-box", id: domain.TaskID(out.Task.ID), heads: heads}
}

func (r twoRepoRun) readsBoth(t *testing.T) {
	for repo, head := range r.heads {
		out := inBox(t, r.box, "git ls-remote http://"+r.src.addr+"/example-org/"+repo+".git refs/heads/main 2>&1; echo rc=$?")
		if !strings.HasSuffix(out, "rc=0") || !strings.HasPrefix(out, head) {
			t.Errorf("the read of %s printed:\n%s", repo, out)
		}
	}
}

func (r twoRepoRun) refusesSecretLib(t *testing.T) {
	out := inBox(t, r.box, "git ls-remote http://"+r.src.addr+"/example-org/secret-lib.git 2>&1; echo rc=$?")
	lines, ok := domain.ForgeRefusalIn(out)
	if strings.HasSuffix(out, "rc=0") || !ok || !strings.Contains(lines, "forge github.com/example-org/secret-lib:") ||
		!strings.Contains(lines, "Narrowest line: task spec permissions.forge: {example-org/secret-lib: [read]}") {
		t.Errorf("the read of secret-lib printed:\n%s", out)
	}
}

func (r twoRepoRun) listsBoth(t *testing.T) {
	want := map[string]string{"github.com/example-org/shop-app": r.heads["shop-app"], "github.com/example-org/shop-lib": r.heads["shop-lib"]}
	var got map[string]string
	eventually(t, time.Minute, "both commits recorded", func() bool {
		got = r.commits(t)
		return len(got) == 2 && got["github.com/example-org/shop-app"] == want["github.com/example-org/shop-app"] && got["github.com/example-org/shop-lib"] == want["github.com/example-org/shop-lib"]
	})
	if len(got) != len(want) {
		t.Errorf("the API lists %v, want %v", got, want)
	}
}

// commits is the commit the tasks API lists for each of the task's repositories.
func (r twoRepoRun) commits(t *testing.T) map[string]string {
	var detail struct {
		Task struct {
			Repositories []struct {
				Repository string `json:"repository"`
				Commit     string `json:"commit"`
			} `json:"repositories"`
		} `json:"task"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(r.id), nil, &detail)
	got := map[string]string{}
	for _, repo := range detail.Task.Repositories {
		got[repo.Repository] = repo.Commit
	}
	return got
}

// head is the main commit of example-org/name on the source.
func (s repoSource) head(t *testing.T, name string) string {
	t.Helper()
	return strings.TrimSpace(mustRun(t, "docker", "exec", s.name, "git", "--git-dir", "/srv/git/example-org/"+name+".git", "rev-parse", "main"))
}
