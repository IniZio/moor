//go:build realrun

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const (
	proposeHome = "example-org/team-home"
	proposeSeed = "repos/github.com/example-org/shop-web/seed-data/SKILL.md"
	proposeLine = "- Teacher login t1. <!-- from: task/1, kind: repo -->\n"
)

// proposeRig is a portal whose home is on a forge, the fake, and a stand-in task running on its repository.
func proposeRig(t *testing.T) (fake *githubtest.Fake, desk string, id domain.TaskID) {
	t.Helper()
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fake = githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web", proposeHome)
	keyFile, err := githubtest.WriteKey(dir)
	must(t, err)
	home := githometest.New(t, proposeHome, githubtest.TokenFor("4242", []string{"team-home"}))
	_, err = home.Commit("main", map[string]string{"README.md": "team home\n"})
	must(t, err)
	fake.SetBranchFile(proposeHome, "main", "README.md", "team home\n")
	pt := &portal{
		bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn,
		env: []string{"PORTAL_HOME_REPO=github.com/" + proposeHome, "PORTAL_HOME_GIT_BASE=" + home.URL(), "PORTAL_HOME_REFRESH=3s"},
	}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moorpr-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Logf("the test removed %d containers, %d networks and %d volumes", len(left["container"]), len(left["network"]), len(left["volume"]))
		}
	})
	src := startSource(t, dir, gitKey)
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(appSettings(t, fake.URL(), keyFile), "")}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err = db.NextTaskID(context.Background())
	must(t, err)
	_, err = task.New(db, clock{}, standinTasks).StartByPerson(context.Background(), task.StartInput{
		ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Look around", By: "Mia",
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	return fake, prefix + "-" + string(id) + "-desk", id
}

// A stand-in calling the propose tool for the home on a forge opens one pull request as the App, however often it
// sends the same proposal, and the desk image holds no propose command.
func TestTheProposeToolOpensOneHomePullRequestForAProposalSentTwice(t *testing.T) {
	fake, desk, id := proposeRig(t)
	send := call("propose", map[string]any{
		"why":   "Note the seed login\n\nTasks keep asking for it.",
		"files": []map[string]string{{"path": proposeSeed, "text": proposeLine}},
	})
	got := playTools(t, desk, send+send, 2)
	for i, a := range got {
		wantText(t, "propose call "+string(rune('1'+i)), a, "^Proposed \\S+ on branch moor/task-"+string(id)+"-[0-9a-f]{8}\\. A person merges or drops it there; carry on with the task\\.\n$")
	}
	if got[0].text != got[1].text {
		t.Errorf("the same proposal answered %q, then %q", got[0].text, got[1].text)
	}
	opened := fake.Opened()
	if len(opened) != 1 || opened[0].Author != githubtest.AppLogin || opened[0].Title != "Note the seed login" || !strings.Contains(got[0].text, opened[0].Branch) {
		t.Fatalf("pull requests %+v after two calls, want the one the App opened, named in %q", opened, got[0].text)
	}
	if text, _ := fake.BranchFile(proposeHome, opened[0].Branch, proposeSeed); text != proposeLine {
		t.Errorf("the branch holds %q, want the proposed file", text)
	}
	if text, _ := fake.BranchFile(proposeHome, "main", proposeSeed); text != "" {
		t.Errorf("main holds %q: a proposal changed the home itself", text)
	}
	if out, err := runCmd("docker", "run", "--rm", "--entrypoint", "sh", image("desk"), "-c", "command -v propose || ls /usr/local/bin/propose"); err == nil {
		t.Errorf("the desk image holds %s", out)
	}
}
