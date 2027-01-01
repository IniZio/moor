//go:build browser

package e2e

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const behaviourKeysDoc = `rules:
  cursor:
    hosts: [api2.cursor.sh]
    credential: cursor
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["POST /**"]
`

// pageDriver opens a signed-in browser on a fresh portal and answers what the page shows.
type pageDriver struct {
	t    *testing.T
	ab   func(args ...string) string
	base string
}

func newPageDriver(t *testing.T, pt *portal, name string) *pageDriver {
	t.Helper()
	session := name + "-" + randHex(t, 4)
	d := &pageDriver{t: t, base: "http://" + pt.addr}
	d.ab = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	d.ab("set", "viewport", "1280", "800")
	return d
}

func (d *pageDriver) open(path string) {
	d.t.Helper()
	d.ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", d.base+path)
}

// text is what a script in the page returns, as a string.
func (d *pageDriver) text(js string) string {
	d.t.Helper()
	var s string
	if err := json.Unmarshal([]byte(d.ab("eval", js)), &s); err != nil {
		d.t.Fatalf("eval %s: %v", js, err)
	}
	return s
}

// becomes waits for js to read want.
func (d *pageDriver) becomes(what, js, want string) {
	d.t.Helper()
	var got string
	if !waitFor(10*time.Second, func() bool { got = d.text(js); return got == want }) {
		d.t.Fatalf("%s reads %q, want %q", what, got, want)
	}
}

// swapMain reads path again into #main, the way the portal's own reloads do, so the page's elements are new ones.
func (d *pageDriver) swapMain(path string) {
	d.t.Helper()
	d.ab("eval", `document.querySelector("#main").dataset.old = "1"`)
	d.ab("eval", `htmx.ajax("GET", "`+path+`", { target: "#main", select: "#main", swap: "outerHTML" })`)
	d.becomes("the swapped #main", `document.querySelector("#main").dataset.old ?? "new"`, "new")
}

// The save bar of Network says what changed, on the form as first loaded and on the form htmx swapped in after it.
func TestTheNetworkSaveBarSaysWhatChangedOnTheFormHtmxSwappedIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	d := newPageDriver(t, pt, "savebar")
	d.open("/settings/network")
	d.swapMain("/settings/network")
	const message = `document.querySelector("[data-savebar-message]").textContent`
	d.ab("fill", "input[name=newbranch]", "release/**")
	d.ab("click", "[data-add-branch]")
	d.becomes("the save bar message", message, "1 change: added branch release/**")
	d.ab("eval", `document.querySelector("#addhostrow").hidden = false`)
	d.ab("fill", "input[name=newhost]", "api.example.com")
	d.becomes("the save bar message", message, "2 changes: added branch release/**; added host api.example.com")
	d.ab("click", "button[type=reset]")
	d.becomes("the save bar", `String(document.querySelector("[data-savebar]").hidden) + " " + document.querySelector("#addhostrow").hidden`, "true true")
}

// A key row that arrives with data-edit-now, as the page does for ?set=, opens its field, whether it was in the page
// as loaded or came in with a swap.
func TestAKeyRowThatArrivesOpenShowsItsFieldOnceHtmxSwappedItIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	pt.saveSettings(t, behaviourKeysDoc)
	d := newPageDriver(t, pt, "keyrow")
	const editing = `String(document.querySelector("tr[data-key=cursor]").hasAttribute("data-editing"))`
	d.open("/settings/keys?set=cursor")
	d.becomes("the row opened at load", editing, "true")
	d.open("/settings/keys")
	d.becomes("the row left closed", editing, "false")
	d.swapMain("/settings/keys?set=cursor")
	d.becomes("the row opened by the swap", editing, "true")
	d.ab("click", "tr[data-key=cursor] [data-key-cancel]")
	d.becomes("the row after Cancel", editing, "false")
}

// Show changes opens a version's changes in place and the button then reads Hide changes, on the page as loaded and
// after a swap.
func TestShowChangesOpensAVersionInPlaceAfterHtmxSwappedTheHistoryIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	pt.saveSettings(t, behaviourKeysDoc)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 1, "text": behaviourKeysDoc + "# second\n"}, nil)
	d := newPageDriver(t, pt, "history")
	d.open("/settings/history")
	d.swapMain("/settings/history")
	const toggle = `[...document.querySelectorAll("[data-diff-toggle]")].find((b) => b.offsetParent)`
	d.becomes("the first toggle", toggle+`.textContent.trim() + " " + `+toggle+`.getAttribute("aria-expanded")`, "Hide changes true")
	d.ab("eval", toggle+".click()")
	d.becomes("the toggle after a press", toggle+`.textContent.trim() + " " + `+toggle+`.getAttribute("aria-expanded")`, "Show changes false")
	d.ab("eval", toggle+".click()")
	d.becomes("the toggle after a second press", toggle+`.textContent.trim() + " " + `+toggle+`.getAttribute("aria-expanded")`, "Hide changes true")
}

// Add a host opens its dialog, Copy works inside it, and Done closes it. A host's rows wait for a refresh
// while its menu is open, and refresh once it closes.
func TestTheHostsPageOpensItsDialogCopiesAndHoldsARefreshWhileAMenuIsOpen(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	d := newPageDriver(t, pt, "hosts")
	d.open("/hosts")
	d.ab("click", "#addbtn")
	d.becomes("the host dialog", `String(document.querySelector("#hostdlg").open)`, "true")
	const copy = `[...document.querySelectorAll("#hostdlg [data-copy]")].find((b) => b.offsetParent)`
	d.ab("eval", copy+".click()")
	d.becomes("the copy button", `["Copied", "Selected"].includes(`+copy+`.getAttribute("aria-label")) ? "told" : "silent"`, "told")
	d.ab("click", "#hostdlg [command=close]")
	d.becomes("the host dialog", `String(document.querySelector("#hostdlg").open)`, "false")
	d.ab("eval", `(() => {
  window.refreshes = 0;
  document.addEventListener("htmx:beforeRequest", (e) => { if (e.target.id === "mrows") window.refreshes++; });
  document.querySelector("#mrows [popover]").showPopover();
  htmx.trigger("#mrows", "sse:hosts");
})()`)
	time.Sleep(time.Second)
	if got := d.text(`String(window.refreshes)`); got != "0" {
		t.Fatalf("the rows refreshed %s times while a menu was open, want 0", got)
	}
	d.ab("eval", `(() => { document.querySelector("#mrows [popover]").hidePopover(); htmx.trigger("#mrows", "sse:hosts"); })()`)
	d.becomes("the refreshes once the menu closed", `String(window.refreshes)`, "1")
}

// A menu that is open closes when a press lands outside it, on the page as loaded and after a swap.
func TestAnOpenMenuClosesOnAPressOutsideAfterHtmxSwappedThePageIn(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	d := newPageDriver(t, pt, "menu")
	d.open("/task-specs")
	d.swapMain("/task-specs")
	d.ab("click", "details#newtask summary")
	d.becomes("the new task menu", `String(document.querySelector("details#newtask").open)`, "true")
	d.ab("click", "h1")
	d.becomes("the new task menu", `String(document.querySelector("details#newtask").open)`, "false")
}
