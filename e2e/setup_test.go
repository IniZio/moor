package e2e

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

const (
	shopSetup = "repos/github.com/example-org/shop-web/setup"
	setupLine = "echo installing deps; sleep 3; echo 42 > setup-ran.txt; test -n \"$https_proxy\"; echo ready\n"
)

// noteTexts are the texts of the task's note rows.
func noteTexts(t *testing.T, pt *portal, id domain.TaskID) []string {
	t.Helper()
	db, err := store.Open(context.Background(), pt.dsn)
	must(t, err)
	defer db.Close()
	rows, err := db.EventsAfter(context.Background(), id, 0, 500)
	must(t, err)
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			out = append(out, n.Text)
		}
	}
	return out
}

func TestARepositorysSetupLineRunsInTheBoxBeforeTheSessionStartsAndItsOutputIsKept(t *testing.T) {
	prefix := "moors4-" + randHex(t, 4)
	pt, dir := homePortal(t, map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n",
		shopSetup:      setupLine,
	})
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	id, svc := runningOn(t, pt, build(t, dir, "cmd/runner"), dir, prefix)
	box, desk := prefix+"-"+string(id)+"-box", prefix+"-"+string(id)+"-desk"

	// The harness writes this file as it starts, which only the runner's session start does.
	eventually(t, time.Minute, "the session's first file", func() bool {
		out, _ := runCmd("docker", "exec", desk, "test", "-e", "/desk/skills.out")
		return out == ""
	})
	if got, err := runCmd("docker", "exec", box, "cat", "/workspace/setup-ran.txt"); err != nil || strings.TrimSpace(got) != "42" {
		t.Errorf("the setup line left %q, %v in the work tree before the session started", got, err)
	}
	if owner, _ := runCmd("docker", "exec", box, "stat", "-c", "%u", "/workspace/setup-ran.txt"); strings.TrimSpace(owner) != "1000" {
		t.Errorf("the setup ran as user %q, want the Box user 1000", owner)
	}
	if got, _ := runCmd("docker", "exec", box, "cat", "/workspace/README.md"); strings.TrimSpace(got) != "shop" {
		t.Errorf("the repository was not checked out before the setup: %q", got)
	}
	want := "setup ran: " + strings.TrimSpace(setupLine) + "\ninstalling deps\nready"
	eventually(t, time.Minute, "the setup note on the task", func() bool { return slices.Contains(noteTexts(t, pt, id), want) })
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}

func TestAFailingSetupLineFailsTheTaskWithItsOutputTailAndStartsNoSession(t *testing.T) {
	prefix := "moors5-" + randHex(t, 4)
	pt, dir := homePortal(t, map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n",
		shopSetup:      "echo installing deps; echo 'no such package: left-pad' >&2; exit 4\n",
	})
	id, _, db := startedOn(t, pt, build(t, dir, "cmd/runner"), dir, prefix)
	var failure string
	eventually(t, 3*time.Minute, "the task failed", func() bool {
		got, err := db.Load(context.Background(), id)
		must(t, err)
		failure = got.Failure
		return got.State == domain.Failed
	})
	for _, want := range []string{"set up github.com/example-org/shop-web with echo installing deps", "installing deps", "no such package: left-pad"} {
		if !strings.Contains(failure, want) {
			t.Errorf("the failure is %q, want it to hold %q", failure, want)
		}
	}
	desk := prefix + "-" + string(id) + "-desk"
	if _, err := runCmd("docker", "exec", desk, "test", "-e", "/desk/skills.out"); err == nil {
		t.Error("the harness started its session after the failed setup")
	}
	left := leftBehind(t, prefix)
	t.Logf("the test removed %d containers, %d networks and %d volumes", len(left["container"]), len(left["network"]), len(left["volume"]))
	if again := remaining(t, prefix); len(again) != 0 {
		t.Errorf("still on the host after the removal: %v", again)
	}
}
