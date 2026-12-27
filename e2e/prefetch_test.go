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

const prefetchSpec = `name: prefetch
on:
  workflow_dispatch:
permissions:
  forge:
    ".": [read]
    example-org/ui-kit: [read]
prompt: Look around
`

// prefetchRig is a portal and a runner of up to three tasks on the submodule source, whose home holds prefetchSpec.
type prefetchRig struct {
	pt     *portal
	src    repoSource
	db     *store.Store
	prefix string
	heads  map[string]string
}

func TestAPrefetchStartBringsEachGrantedRepositoryInWithNoBoxAndAnOldRecordRunsAsBefore(t *testing.T) {
	dockerTest(t)
	r, link := startPrefetchRig(t)
	old := r.runSpec(t)
	_, err := r.db.KeepLock(context.Background(), old, domain.Lock{Repos: []domain.LockRepo{{Repo: "github.com/example-org/shop-app"}, {Repo: "github.com/example-org/ui-kit"}}})
	must(t, err)
	fresh := r.runSpec(t)
	link()
	for _, id := range []domain.TaskID{old, fresh} {
		eventually(t, 3*time.Minute, "task "+string(id)+" running", taskIs(t, r.db, id, domain.Running))
	}
	t.Run("both trees and their imports are on the desk, with no Box", func(t *testing.T) { r.prefetched(t, fresh) })
	t.Run("the tasks API lists both recorded commits", func(t *testing.T) { r.recorded(t, fresh) })
	t.Run("an old record keeps its tree at /workspace", func(t *testing.T) { r.rootTree(t, old) })
	t.Run("a free prompt with no grant gets the four lines for a private repository", func(t *testing.T) { r.refusedFree(t) })
	for _, id := range []domain.TaskID{old, fresh} {
		_, err := task.New(r.db, clock{}, standinTasks).Cancel(context.Background(), id)
		must(t, err)
	}
	eventually(t, 2*time.Minute, "the tasks' containers removed", func() bool { return len(remaining(t, r.prefix+"-")) == 0 })
}

// startPrefetchRig starts the source, the fake forge and the portal, and gives the rig and a func that links the runner.
func startPrefetchRig(t *testing.T) (*prefetchRig, func()) {
	t.Helper()
	dir := t.TempDir()
	r := &prefetchRig{src: startSubmodules(t, dir), prefix: "moorpf-" + randHex(t, 4)}
	t.Cleanup(func() {
		if left := leftBehind(t, r.prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	r.heads = map[string]string{"shop-app": r.src.head(t, "shop-app"), "ui-kit": r.src.head(t, "ui-kit"), "secret-lib": r.src.head(t, "secret-lib")}
	fakeURL, keyFile := fakeGitHub(t, dir, "-repo-token", "ui-kit="+uiKitToken, "-installed", "example-org/shop-app", "-installed", "example-org/ui-kit", "-installed", "example-org/secret-lib",
		"-private", "example-org/shop-app", "-submodule", "example-org/shop-app=../ui-kit.git", "-head", "example-org/ui-kit="+r.heads["ui-kit"], "-head", "example-org/secret-lib="+r.heads["secret-lib"])
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "prefetch.yaml"), []byte(prefetchSpec), 0o644))
	r.pt = &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	runnerBin := build(t, dir, "cmd/runner")
	r.pt.start(t)
	r.pt.saveSettings(t, r.src.readSettings(appSettings(fakeURL)), appSecrets(t, keyFile))
	db, err := store.Open(context.Background(), r.pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	r.db = db
	return r, func() {
		keyPath := dir + "/runner.key"
		mid := joined(t, r.pt, runnerBin, keyPath)
		start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + r.pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", r.prefix, "-slots", "3"}, r.src.runnerArgs()...)...)
	}
}

func (r *prefetchRig) runSpec(t *testing.T) domain.TaskID {
	t.Helper()
	var out struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	r.pt.call(t, "POST", "/api/task-specs/prefetch/run", map[string]string{"input": "github.com/example-org/shop-app"}, &out)
	return domain.TaskID(out.Task.ID)
}

func (r *prefetchRig) desk(id domain.TaskID) string { return r.prefix + "-" + string(id) + "-desk" }

func (r *prefetchRig) onDesk(id domain.TaskID, script string) string {
	out, _ := runCmd("docker", "exec", r.desk(id), "bash.real", "-c", script)
	return strings.TrimSpace(out)
}

func (r *prefetchRig) prefetched(t *testing.T, id domain.TaskID) {
	imports := r.onDesk(id, "cat /desk/imports.out")
	for _, want := range []string{"/workspace/shop-app/CLAUDE.md Marker shop-app claude", "/workspace/ui-kit/AGENTS.md Marker ui-kit agents"} {
		if !strings.Contains(imports, want) {
			t.Errorf("the harness imported at launch:\n%s\nwant %q", imports, want)
		}
	}
	for repo, head := range r.heads {
		eventually(t, 2*time.Minute, repo+" checked out", func() bool {
			return r.onDesk(id, "git -C /workspace/"+repo+" rev-parse HEAD") == head
		})
	}
	if out, err := runCmd("docker", "inspect", "-f", "{{.Name}}", r.prefix+"-"+string(id)+"-box"); err == nil {
		t.Errorf("a prefetch start made a Box: %s", out)
	}
}

func (r *prefetchRig) recorded(t *testing.T, id domain.TaskID) {
	run := twoRepoRun{pt: r.pt, id: id}
	want := map[string]string{"github.com/example-org/shop-app": r.heads["shop-app"], "github.com/example-org/ui-kit": r.heads["ui-kit"]}
	var got map[string]string
	eventually(t, time.Minute, "both commits recorded", func() bool {
		got = run.commits(t)
		return len(got) == 2 && got["github.com/example-org/shop-app"] == want["github.com/example-org/shop-app"] && got["github.com/example-org/ui-kit"] == want["github.com/example-org/ui-kit"]
	})
}

func (r *prefetchRig) rootTree(t *testing.T, id domain.TaskID) {
	if got := r.onDesk(id, "git -C /workspace rev-parse HEAD; ls -A /workspace"); !strings.HasPrefix(got, r.heads["shop-app"]) || strings.Contains(got, "shop-app") {
		t.Errorf("the old record's desk shows:\n%s\nwant shop-app checked out at /workspace", got)
	}
}

func (r *prefetchRig) refusedFree(t *testing.T) {
	var got struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	r.pt.call(t, "POST", "/api/tasks", map[string]any{"repository": "example-org/shop-app", "prompt": "go", "forge": []string{}}, &got)
	id := domain.TaskID(got.Task.ID)
	eventually(t, 3*time.Minute, "the free prompt running", taskIs(t, r.db, id, domain.Running))
	if ls := r.onDesk(id, "ls -A /workspace"); ls != "" {
		t.Errorf("a free prompt with no grant has %q in /workspace, want nothing", ls)
	}
	out := inBox(t, r.prefix+"-"+string(id)+"-box", "git clone -q http://"+r.src.addr+"/example-org/shop-app.git /tmp/app 2>&1; echo rc=$?")
	lines, ok := domain.ForgeRefusalIn(out)
	if strings.HasSuffix(out, "rc=0") || !ok || !strings.Contains(lines, "repository github.com/example-org/shop-app:") {
		t.Errorf("the clone printed:\n%s", out)
	}
	_, err := task.New(r.db, clock{}, standinTasks).Cancel(context.Background(), id)
	must(t, err)
}
