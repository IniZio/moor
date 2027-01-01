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

// fakeSockets stands in for the page's WebSocket: a socket opens at once and stays open until the page closes it, so
// the count of open ones is the terminals the page holds, whatever the portal answers.
const fakeSockets = `(() => {
  window.socks = [];
  window.WebSocket = class {
    static OPEN = 1;
    constructor(url) { this.url = url; this.readyState = 0; socks.push(this); setTimeout(() => { this.readyState = 1; this.onopen?.(); }, 0); }
    send() {}
    close() { this.readyState = 3; }
  };
  return 0;
})()`

const openTerminals = `socks.filter((s) => s.readyState === 1 && s.url.includes("/terminal?")).length`

// The Agent tab's terminal holds one socket. When htmx draws the run page's body again, the old terminal closes its
// socket and the new one opens its own; when the terminal leaves the page, its socket closes and no other opens.
func TestTheAgentTerminalHoldsOneSocketAcrossARedrawAndClosesItWhenItLeavesThePage(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err := db.NextTaskID(ctx)
	must(t, err)
	_, err = task.New(db, clock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Ship the fix", By: "Mia"})
	must(t, err)
	session := "termbehaviour-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	reads := func(what, js, want string) {
		t.Helper()
		var got string
		if !waitFor(5*time.Second, func() bool { got = ab("eval", js); return got == want }) {
			t.Fatalf("%s reads %s, want %s", what, got, want)
		}
	}
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/tasks/"+string(id)+"/activity")
	ab("wait", `.mo-run-tabs a[data-tab="agent"]`)
	ab("eval", fakeSockets)
	ab("click", `.mo-run-tabs a[data-tab="agent"]`)
	reads("the open terminal sockets on the Agent tab", openTerminals, "1")

	reads("the elements left from before the redraw", redrawRun, "0")
	reads("the open terminal sockets after the redraw", openTerminals, "1")
	reads("the sockets opened in all", `socks.length`, "2")

	ab("eval", `(() => { const run = document.getElementById("run"); htmx.swap(run, "", { swapStyle: "innerHTML" }, { contextElement: run }); return 0; })()`)
	reads("the open terminal sockets after the terminal left", openTerminals, "0")
	time.Sleep(2 * time.Second)
	reads("the sockets opened in all, two seconds later", `socks.length`, "2")
}
