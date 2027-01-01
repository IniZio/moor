//go:build browser

package e2e

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// openAsMia opens the portal as Mia in a fresh agent-browser session and returns the driver for it.
func openAsMia(t *testing.T, name string, pt *portal, path string) func(args ...string) string {
	t.Helper()
	session := name + "-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+path)
	return ab
}

// swapIn reads path into #main the way a page swap does, so what the page carries is bound by the swap and not by the load.
const swapIn = `htmx.ajax("GET", %q, {target: "#main", select: "#main", swap: "outerHTML"})`

func evalString(t *testing.T, ab func(...string) string, js string) string {
	t.Helper()
	var s string
	must(t, json.Unmarshal([]byte(ab("eval", js)), &s))
	return s
}

// A page that carries the Inbox is swapped in from another page. j and k walk the rows, and the row that shows is the
// one the address of the detail names.
func TestTheInboxKeysWalkTheRowsOfAnInboxSwappedIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	for i, id := range []string{"701", "702", "703"} {
		made := time.Date(2026, 11, 20, 12, 0, i, 0, time.UTC)
		task := domain.Task{ID: domain.TaskID(id), Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Prompt of " + id, StartedBy: "Mia", State: domain.Done, CreatedAt: made, EndedAt: at, KeepUntil: at.Add(24 * time.Hour), LastSeq: 1}
		ev := domain.EventRow{Task: task.ID, Seq: 1, At: made, Kind: domain.KindNote, Data: json.RawMessage(`{"text":"seeded"}`)}
		_, err := db.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: []domain.EventRow{ev}})
		must(t, err)
	}
	ab := openAsMia(t, "inboxkeys", pt, "/tasks")
	ab("wait", "#main")
	ab("eval", strings.Replace(swapIn, "%q", `"/inbox"`, 1))
	ab("wait", "#inbox-list a[data-row]")
	current := func() string {
		return evalString(t, ab, `[...document.querySelectorAll("#inbox-list a[data-row]")].map((r) => (r.hasAttribute("aria-current") ? "*" : "-") + new URL(r.href).searchParams.get("item")).join(" ") + "|" + (document.querySelector("#inbox-detail")?.dataset.item ?? "")`)
	}
	at1 := func(want string) {
		t.Helper()
		var got string
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			if got = current(); got == want {
				return
			}
		}
		t.Fatalf("the rows and the detail read %q, want %q", got, want)
	}
	rows := evalString(t, ab, `[...document.querySelectorAll("#inbox-list a[data-row]")].map((r) => new URL(r.href).searchParams.get("item")).join(" ")`)
	keys := strings.Fields(rows)
	if len(keys) != 3 {
		t.Fatalf("the swapped-in Inbox lists rows %q, want 3", rows)
	}
	ab("click", "#inbox-list a[data-row]")
	at1("*" + keys[0] + " -" + keys[1] + " -" + keys[2] + "|" + keys[0])
	ab("press", "j")
	at1("-" + keys[0] + " *" + keys[1] + " -" + keys[2] + "|" + keys[1])
	ab("press", "k")
	at1("*" + keys[0] + " -" + keys[1] + " -" + keys[2] + "|" + keys[0])
}

// The notifications switch sits on a page swapped in, and it wakes when the swap puts it there: it leaves disabled once
// the browser has told whether it holds a subscription.
func TestTheNotificationsSwitchWakesOnAPageSwappedIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ab := openAsMia(t, "pushswitch", pt, "/tasks")
	ab("wait", "#main")
	ab("eval", strings.Replace(swapIn, "%q", `"/repos"`, 1))
	ab("wait", "#push:not(:disabled)")
	if got := evalString(t, ab, `String(document.getElementById("push").checked)`); got != "false" {
		t.Errorf("the switch reads checked %s before anyone turned it on, want false", got)
	}
}

// A host of the editor sits on a page swapped in. The swap is what asks for the editor's script, so the host gets its
// editor without a reload.
func TestTheEditorOpensInAHostOfAPageSwappedIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ab := openAsMia(t, "editorswap", pt, "/tasks")
	ab("wait", "#main")
	if got := evalString(t, ab, `String(document.querySelector("script[src='/static/editor-cm.js']") !== null)`); got != "false" {
		t.Fatalf("a page with no host has the editor script %s, want false", got)
	}
	ab("eval", strings.Replace(swapIn, "%q", `"/settings/yaml"`, 1))
	ab("wait", ".cm-host .cm-editor")
}
