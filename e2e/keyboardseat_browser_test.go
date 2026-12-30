//go:build browser

package e2e

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const miaHolds = "Mia has the keyboard."

// pageAs is the task page as person loads it from pt.
func pageAs(t *testing.T, pt *portal, id domain.TaskID, person string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+pt.addr+"/tasks/"+string(id), nil)
	must(t, err)
	req.Header.Set(userHeader, person)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET the page of %s as %s: %s", id, person, resp.Status)
	}
	return string(b)
}

// Ana's page is on the replica without the task's link while Mia types in the task's terminal through it. Ana's message
// box shuts and names Mia on the live page, on a fresh load and on the other replica, Mia's own box stays open, and Ana's
// opens again once Mia's terminal closes.
func TestTheMessageBoxOnTheReplicaWithoutTheLinkShutsWhileAnotherPersonHasTheKeyboard(t *testing.T) {
	dockerTest(t)
	dir := t.TempDir()
	prefix := "moore2e-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	linked, viewing := replicas(t, pgtest.SchemaDSN(t), build(t, dir, "cmd/portal"))
	id, svc := runningOn(t, linked, build(t, dir, "cmd/runner"), dir, prefix)
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	page := asPerson(t, viewing.addr, "Ana") + "/tasks/" + string(id)
	ab := screenBrowser(t, page, "1400", "900")
	box := func() string {
		return ab("eval", "(() => { const b = document.querySelector('#msg textarea'); return b ? b.placeholder + (b.disabled ? ' (shut)' : ' (open)') : 'no box' })()")
	}
	says := func(what string, ok func(string) bool) {
		t.Helper()
		var got string
		for deadline := time.Now().Add(30 * time.Second); !ok(got); time.Sleep(500 * time.Millisecond) {
			if time.Now().After(deadline) {
				ab("screenshot", filepath.Join(shots, "keyboard-seat.png"))
				t.Fatalf("Ana's message box reads %q, want %s", got, what)
			}
			got = box()
		}
	}
	open := func(got string) bool { return strings.Contains(got, "Message ") && strings.Contains(got, "(open)") }
	held := func(got string) bool { return strings.Contains(got, miaHolds) && strings.Contains(got, "(shut)") }
	says("an open box", open)

	mia := attachTerm(t, viewing, id, "Mia", "steer")
	mia.types(t, "half-a-line")
	says("a box shut for Mia on the live page", held)
	ab("open", page)
	says("a box shut for Mia on a fresh load", held)
	if got := pageAs(t, linked, id, "Ana"); !strings.Contains(got, miaHolds) {
		t.Errorf("Ana's page on the replica with the link does not say %q", miaHolds)
	}
	if got := pageAs(t, viewing, id, "Mia"); strings.Contains(got, miaHolds) {
		t.Errorf("Mia's own page says %q", miaHolds)
	}

	_ = mia.c.Close(websocket.StatusNormalClosure, "")
	says("an open box once Mia's terminal closed", open)
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}
