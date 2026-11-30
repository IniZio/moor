package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// staleImages are image flags a runner kept from an older release, which must no longer decide what a task runs.
var staleImages = []string{"-box-image", "moor-fresh-box:gone", "-desk-image", "moor-fresh-desk:gone", "-relay-image", "moor-fresh-relay:gone", "-proxy-image", "moor-fresh-proxy:gone"}

func TestATaskRunsOnTheImagesThePortalNamesNotTheRunnersFlags(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	prefix := "moore2e-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, gitKey)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn, env: []string{"PORTAL_RUNNER_ARGS=" + strings.Join(images, " ")}}
	runnerBin := build(t, dir, "cmd/runner")
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(settingsDoc, "")}, nil)
	id, line := addMachine(t, pt, dir, prefix, append(append([]string(nil), staleImages...), "-keep-old-images", "-clone-url", "http://"+src.addr+"/{path}.git"))
	sh := runInShell(t, dir, "join", runnerBin, line...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, id) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	tid := startPersonTask(t, db)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, tid, domain.Running))
	wakeBox(t, prefix+"-"+string(tid)+"-desk")
	for part, want := range map[string]string{"box": image("box"), "desk": image("desk"), "relay": image("relay"), "boxproxy": image("proxy"), "deskproxy": image("proxy")} {
		if got := docker(t, "inspect", "-f", "{{.Config.Image}}", prefix+"-"+string(tid)+"-"+part); len(got) != 1 || got[0] != want {
			t.Errorf("the %s runs %v, want the portal's %s", part, got, want)
		}
	}
	pt.call(t, "POST", "/api/machines/"+id+"/revoke", nil, nil)
	select {
	case err := <-sh.done:
		must(t, err)
	case <-time.After(time.Minute):
		t.Fatal("the revoked runner kept running")
	}
}
