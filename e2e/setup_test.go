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

var shopWeb = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}

const setupLine = "echo installing deps; sleep 3; echo 42 > setup-ran.txt; test -n \"$https_proxy\"; echo ready\n"

// boxUID is the host uid the Box image's user has.
func boxUID(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(mustRun(t, "docker", "run", "--rm", "--entrypoint", "id", image("box"), "-u"))
}

// saveSetup saves the repository's spec with the setup line, the one place the portal reads a setup line from.
func saveSetup(t *testing.T, dsn, line string) {
	t.Helper()
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	text, err := json.Marshal(strings.TrimSpace(line))
	must(t, err)
	_, err = db.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopWeb, Text: "setup: " + string(text) + "\n", By: "mia", At: time.Now()})
	must(t, err)
}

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

func TestARepositorysSetupLineRunsInTheBoxAtTheFirstCommandAndItsOutputIsKept(t *testing.T) {
	prefix := "moors4-" + randHex(t, 4)
	pt, dir := homePortal(t, map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n",
	})
	saveSetup(t, pt.dsn, setupLine)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	id, svc := runningOn(t, pt, build(t, "cmd/runner"), dir, prefix)
	box, desk := prefix+"-"+string(id)+"-box", prefix+"-"+string(id)+"-desk"

	// The harness writes this file as it starts, which only the runner's session start does.
	eventually(t, time.Minute, "the session's first file", func() bool {
		out, _ := runCmd("docker", "exec", desk, "test", "-e", "/desk/skills.out")
		return out == ""
	})
	wakeBox(t, desk)
	if got, err := runCmd("docker", "exec", box, "cat", "/workspace/shop-web/setup-ran.txt"); err != nil || strings.TrimSpace(got) != "42" {
		t.Errorf("the setup line left %q, %v in the work tree before the first command ran", got, err)
	}
	if owner, _ := runCmd("docker", "exec", box, "stat", "-c", "%u", "/workspace/shop-web/setup-ran.txt"); strings.TrimSpace(owner) != boxUID(t) {
		t.Errorf("the setup ran as user %q, want the Box user %s", owner, boxUID(t))
	}
	if got, _ := runCmd("docker", "exec", box, "cat", "/workspace/shop-web/README.md"); strings.TrimSpace(got) != "shop" {
		t.Errorf("the repository was not checked out before the setup: %q", got)
	}
	want := "setup ran: " + strings.TrimSpace(setupLine) + "\ninstalling deps\nready"
	eventually(t, time.Minute, "the setup note on the task", func() bool { return slices.Contains(noteTexts(t, pt, id), want) })
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}

func TestAFailingSetupLineFailsTheFirstCommandWithItsOutputTailAndTheTaskRunsOn(t *testing.T) {
	prefix := "moors5-" + randHex(t, 4)
	pt, dir := homePortal(t, map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n",
	})
	saveSetup(t, pt.dsn, "echo installing deps; echo 'no such package: left-pad' >&2; exit 4\n")
	t.Cleanup(func() { leftBehind(t, prefix) })
	id, svc, db := startedOn(t, pt, build(t, "cmd/runner"), dir, prefix)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	desk := prefix + "-" + string(id) + "-desk"
	_, failure, code := deskShell(t, desk, "true")
	for _, want := range []string{"set up github.com/example-org/shop-web with echo installing deps", "installing deps", "no such package: left-pad"} {
		if code != 125 || !strings.Contains(failure, want) {
			t.Errorf("the first command exited %d with %q, want 125 and %q", code, failure, want)
		}
	}
	if got, err := db.Load(context.Background(), id); err != nil || got.State != domain.Running {
		t.Errorf("after the failed setup the task is %s, %v, want running", got.State, err)
	}
	if !slices.ContainsFunc(noteTexts(t, pt, id), func(n string) bool { return strings.HasPrefix(n, domain.PhaseSetupFailed+": ") }) {
		t.Errorf("no note ends the setup step: %q", noteTexts(t, pt, id))
	}
	if _, errOut, code := deskShell(t, desk, "true"); code != 0 {
		t.Errorf("the command after the failed setup exited %d: %s", code, errOut)
	}
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes released", func() bool { return len(remaining(t, prefix)) == 0 })
}
