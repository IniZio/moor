package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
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

func TestASpecGrantsTwoRepositoriesAndRefusesAThirdInFourLines(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	src := startSubmodules(t, dir)
	appHead, libHead := src.head(t, "shop-app"), src.head(t, "shop-lib")
	fakeURL, keyFile := fakeGitHub(t, dir, "-repo-token", "ui-kit="+uiKitToken, "-installed", "example-org/ui-kit", "-installed", "example-org/shop-lib", "-installed", "example-org/secret-lib",
		"-submodule", "example-org/shop-app=../ui-kit.git", "-head", "example-org/shop-lib="+libHead)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moorrl-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.readSettings(appSettings(t, fakeURL, keyFile))}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	spec, err := yamlfile.ParseTaskSpec([]byte(twoRepoSpec))
	must(t, err)
	svc := task.New(db, clock{}, standinTasks)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	app := domain.Repo{Host: "github.com", Path: "example-org/shop-app"}
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: app, Prompt: spec.Prompt, By: "Mia", Forge: spec.Forge})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	box := prefix + "-" + string(id) + "-box"

	t.Run("the Box reads both granted repositories", func(t *testing.T) {
		for repo, head := range map[string]string{"shop-app": appHead, "shop-lib": libHead} {
			out := inBox(t, box, "git ls-remote http://"+src.addr+"/example-org/"+repo+".git refs/heads/main 2>&1; echo rc=$?")
			if !strings.HasSuffix(out, "rc=0") || !strings.HasPrefix(out, head) {
				t.Errorf("the read of %s printed:\n%s", repo, out)
			}
		}
	})
	t.Run("a read of an ungranted private repository gets the four lines naming it", func(t *testing.T) {
		out := inBox(t, box, "git ls-remote http://"+src.addr+"/example-org/secret-lib.git 2>&1; echo rc=$?")
		lines, ok := domain.ForgeRefusalIn(out)
		if strings.HasSuffix(out, "rc=0") || !ok || !strings.Contains(lines, "forge github.com/example-org/secret-lib:") ||
			!strings.Contains(lines, "Narrowest line: task spec permissions.forge: {example-org/secret-lib: [read]}") {
			t.Errorf("the read of secret-lib printed:\n%s", out)
		}
	})
	t.Run("the tasks API lists both repositories with their recorded commits", func(t *testing.T) {
		want := map[string]string{"github.com/example-org/shop-app": appHead, "github.com/example-org/shop-lib": libHead}
		var got map[string]string
		eventually(t, time.Minute, "both commits recorded", func() bool {
			var detail struct {
				Task struct {
					Repositories []struct {
						Repository string `json:"repository"`
						Commit     string `json:"commit"`
					} `json:"repositories"`
				} `json:"task"`
			}
			pt.call(t, "GET", "/api/tasks/"+string(id), nil, &detail)
			got = map[string]string{}
			for _, r := range detail.Task.Repositories {
				got[r.Repository] = r.Commit
			}
			return len(got) == 2 && got["github.com/example-org/shop-app"] == appHead && got["github.com/example-org/shop-lib"] == libHead
		})
		if len(got) != len(want) {
			t.Errorf("the API lists %v, want %v", got, want)
		}
	})
	_, err = svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(id))) == 0 })
}

// head is the main commit of example-org/name on the source.
func (s repoSource) head(t *testing.T, name string) string {
	t.Helper()
	return strings.TrimSpace(mustRun(t, "docker", "exec", s.name, "git", "--git-dir", "/srv/git/example-org/"+name+".git", "rev-parse", "main"))
}
