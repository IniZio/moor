//go:build browser

package e2e

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// The stage's tabs switch in the page: from Agent, a click on Screen keeps the same document, shows the Screen pane and
// puts its address in the bar, and back returns to Agent in the same document.
func TestTheScreenTabOpensInThePageAndBackReturnsToAgent(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err := db.NextTaskID(ctx)
	must(t, err)
	_, err = task.New(db, clock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Show the screen", By: "Mia"})
	must(t, err)
	session := "screentab-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	base := "http://" + pt.addr + "/tasks/" + string(id)
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", base+"/agent")
	ab("wait", `.mo-run-tabs a[data-tab="screen"]`)
	ab("eval", "window.samePage = 'yes'")
	shown := func(want string) {
		t.Helper()
		state := `[location.pathname, window.samePage, [...document.querySelectorAll(".mo-run-pane")].filter((p) => !p.hidden).map((p) => p.dataset.part).join(",")].join("|")`
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if got = ab("eval", state); got == want {
				return
			}
		}
		t.Fatalf("the page reads %s, want %q", got, want)
	}
	ab("click", `.mo-run-tabs a[data-tab="screen"]`)
	shown(`"/tasks/` + string(id) + `/screen|yes|screen"`)
	ab("back")
	shown(`"/tasks/` + string(id) + `/agent|yes|agent"`)
}
