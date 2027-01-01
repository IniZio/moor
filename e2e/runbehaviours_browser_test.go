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

// redrawRun swaps fresh server HTML into #run with htmx, so every element the run page's behaviours bound is new.
const redrawRun = `(async () => {
  const run = document.getElementById('run');
  run.querySelectorAll('*').forEach((el) => { el.dataset.old = '1'; });
  const html = await (await fetch(location.href)).text();
  const fresh = new DOMParser().parseFromString(html, 'text/html').getElementById('run');
  htmx.swap(run, fresh.innerHTML, { swapStyle: 'innerHTML' }, { contextElement: run });
  return run.querySelectorAll('[data-old]').length;
})()`

// After htmx draws the run page's body again, its behaviours bind the new elements: a tab opens in the page, the
// conversation stays at its end until the reader scrolls up, Enter in the message box sends it, and a press on an
// answer sends it, here to a task that takes none, so the portal's own words for the refusal show.
func TestTheRunPageStillSwitchesScrollsSendsAndAnswersAfterHtmxDrawsItsBodyAgain(t *testing.T) {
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
	for _, key := range []string{"a", "b", "c", "d", "e", "f"} {
		_, err = db.AddAsk(ctx, domain.Ask{Task: id, Key: key, Kind: domain.AskQuestion, Text: "Which branch, " + key + "?", Options: []string{"main", "next"}, Created: time.Now()})
		must(t, err)
	}
	session := "runbehaviours-" + randHex(t, 4)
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
	base := "http://" + pt.addr + "/tasks/" + string(id)
	ab("set", "viewport", "1280", "420")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", base+"/agent")
	ab("wait", `form.reply button[data-answer="main"]`)
	reads("the elements left from before the redraw", redrawRun, "0")

	ab("click", `.mo-run-tabs a[data-tab="activity"]`)
	reads("the address and the shown pane", `location.pathname + "|" + [...document.querySelectorAll(".mo-run-pane")].filter((p) => !p.hidden).map((p) => p.dataset.part).join(",")`, `"/tasks/`+string(id)+`/activity|activity"`)

	const scroller = `[...document.querySelectorAll("#run-scroll, #run-scroll .os-conversation")].find((el) => el.scrollHeight > el.clientHeight)`
	reads("the conversation's distance from its end", `(() => { const el = `+scroller+`; return el ? el.scrollHeight - el.scrollTop - el.clientHeight < 48 : "no scroll"; })()`, "true")
	ab("eval", `(() => { const el = `+scroller+`; el.scrollTop = 0; el.dispatchEvent(new Event("scroll")); return 0; })()`)
	ab("eval", `(() => { document.querySelector("#run-scroll .os-conversation").append(document.createElement("p")); return 0; })()`)
	time.Sleep(300 * time.Millisecond)
	reads("the conversation scrolled up by the reader", scroller+`.scrollTop`, "0")

	ab("eval", countPosts)
	ab("fill", "#msg textarea", "Use main")
	ab("press", "Enter")
	reads("the POSTs sent by Enter in the message box", "window.posts", "1")

	ab("click", `form.reply button[data-answer="main"]`)
	var toast string
	if !waitFor(5*time.Second, func() bool {
		toast = ab("eval", `document.querySelector("#notes [data-failed-text]")?.textContent ?? ""`)
		return strings.Contains(toast, "transition refused: answered on queued")
	}) {
		t.Fatalf("the toast after a press on main reads %s, want the portal's refusal", toast)
	}
}
