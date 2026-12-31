package e2e

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// makeForRepo makes Mia's Box api for shop-web on the rig's host as POST /api/boxes with a repository does once its
// check passed, the lazy rig having no GitHub App for that check, and waits for the make to end in state.
func makeForRepo(t *testing.T, l *lazyTask, state domain.HeldBoxState) domain.Box {
	t.Helper()
	ctx := context.Background()
	ms, err := l.db.Machines(ctx)
	must(t, err)
	if len(ms) == 0 {
		t.Fatal("no host is linked")
	}
	now := time.Now()
	b, err := l.db.MakeBox(ctx, domain.Box{
		Owner: "Mia", Name: "api", Host: ms[0].ID, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"},
		State: domain.HeldBoxCreating, SleepAfter: time.Hour, CreatedAt: now, ChangedAt: now,
	})
	must(t, err)
	eventually(t, 5*time.Minute, "Box api "+string(state), func() bool {
		got, err := l.db.BoxByKey(ctx, b.Key)
		if err == nil {
			b = got
		}
		return err == nil && got.State == state
	})
	return b
}

// A Box made for a repository has the repository's tree and the file its setup line writes before any task works in
// it, and a task then started in it on that repository runs no setup and reads the file.
func TestABoxMadeForARepositoryHasItsTreeSetUpAndATaskOnItRunsNoSetup(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: "echo installed > setup-ran.txt\n", runner: []string{"-slots", "4"}})
	b := makeForRepo(t, l, domain.HeldBoxRunning)
	box := l.prefix + "-" + string(b.Key) + "-box"
	if ran, err := runCmd("docker", "exec", box, "cat", "/workspace/shop-web/setup-ran.txt"); err != nil || ran != "installed\n" {
		t.Fatalf("the made Box's setup file reads %q, %v, want installed", ran, err)
	}
	if _, err := runCmd("docker", "exec", box, "git", "-C", "/workspace/shop-web", "rev-parse", "HEAD"); err != nil {
		t.Fatalf("the made Box has no tree of shop-web: %v", err)
	}
	// Mia is a name a sign-in header gave, which gitIdentity gives no identity, so the tree names no user, as a task of hers has none.
	if name, err := runCmd("docker", "exec", box, "git", "-C", "/workspace/shop-web", "config", "--local", "--get", "user.name"); err == nil || name != "" {
		t.Fatalf("the made Box's tree names the user %q, %v, want none for a maker with no identity", name, err)
	}
	id := startInBox(t, l, b.Key)
	mainReady(t, l, id)
	got := playTools(t, l.prefix+"-"+string(id)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "cat setup-ran.txt"})+held, 1)
	wantText(t, "box_exec main in the task", got[0], `^installed\nexit 0 after `)
	if notes := slices.DeleteFunc(noteTexts(t, l.pt, id), func(n string) bool { return !strings.HasPrefix(n, domain.PhaseSetup) }); len(notes) != 0 {
		t.Errorf("the task's setup notes are %q, want none", notes)
	}
	_, err := l.svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == ""
	})
	deleteBoxAPI(t, l)
	l.cancel(t)
}

// A Box made for a repository whose setup line fails is failed, with the line and its last lines as the reason.
func TestABoxMadeForARepositoryWhoseSetupFailsIsFailedWithItsLastLines(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: "echo installing deps; echo 'no such package: left-pad' >&2; exit 4\n", runner: []string{"-slots", "4"}})
	b := makeForRepo(t, l, domain.HeldBoxFailed)
	if !strings.Contains(b.Reason, "no such package: left-pad") {
		t.Errorf("the failed Box's reason is %q, want the line's last lines", b.Reason)
	}
	t.Logf("the failed Box's reason: %q", b.Reason)
	deleteBoxAPI(t, l)
	l.cancel(t)
}

// deleteBoxAPI deletes Mia's Box api and waits for it to leave the list.
func deleteBoxAPI(t *testing.T, l *lazyTask) {
	t.Helper()
	portal := headerProxy(t, l.pt.addr, "Mia")
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err := http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
}
