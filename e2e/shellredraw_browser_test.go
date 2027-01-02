//go:build browser

package e2e

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// markShell keeps the terminal element sel holds, and counts the swaps htmx makes in the page from now on.
const markShell = `(() => {
  window.keptTerm = document.querySelector(%q);
  window.swaps = 0;
  document.body.addEventListener('htmx:afterSwap', () => { window.swaps++; });
  return !!window.keptTerm;
})()`

// shellKept says whether the terminal sel holds is still the one markShell kept, after at least one swap.
const shellKept = `String(window.swaps > 0) + "|" + String(document.querySelector(%q) === window.keptTerm)`

// A person's open shell, and the agent's terminal, live through the page drawing itself again: the task page redraws
// its body every 15s while the task runs and the held Box's page redraws its live part when who is here or what it
// was refused changes. The terminal element stays, the shell keeps what it printed and the next line reaches it.
func TestAnOpenShellLivesThroughThePageDrawingItselfAgain(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	portal := asPerson(t, l.pt.addr, "Mia")
	ab := agentBrowser(t, "redraw-"+randHex(t, 4))
	ab("set", "viewport", "1280", "800")
	text := func(js string) string { return evalString(t, ab, js) }
	rows := func(sel string) string {
		return strings.ReplaceAll(text(`document.querySelector(`+strconv.Quote(sel+" .xterm-rows")+`)?.innerText ?? ""`), "\n", "")
	}
	kept := func(what, sel string, redraw func()) {
		t.Helper()
		if ab("eval", fmt.Sprintf(markShell, sel+" .xterm")) != "true" {
			t.Fatalf("%s: no terminal under %s", what, sel)
		}
		redraw()
		var got string
		if !waitFor(40*time.Second, func() bool { got = text(fmt.Sprintf(shellKept, sel+" .xterm")); return strings.HasPrefix(got, "true|") }) {
			t.Fatalf("%s: the page never drew itself again", what)
		}
		if got != "true|true" {
			t.Fatalf("%s: after the page drew itself again the terminal under %s is a new one; it reads %q", what, sel, rows(sel))
		}
	}
	shell := func(what, sel string, redraw func()) {
		t.Helper()
		eventually(t, 30*time.Second, what+": the shell connected", func() bool { return text(`document.getElementById("boxsays")?.textContent ?? ""`) == live })
		type1 := func(line string) {
			ab("click", sel)
			ab("keyboard", "type", line)
			ab("press", "Enter")
		}
		type1("echo before-$((40+2))")
		eventually(t, 30*time.Second, what+": the shell answered", func() bool { return strings.Contains(rows(sel), "before-42") })
		kept(what, sel, redraw)
		type1("echo after-$((40+2))")
		eventually(t, 30*time.Second, what+": the same shell answered after the redraw", func() bool {
			r := rows(sel)
			return strings.Contains(r, "before-42") && strings.Contains(r, "after-42")
		})
	}
	waitRedraw := func() {}

	ab("open", portal+"/tasks/"+string(l.id)+"/agent")
	eventually(t, 30*time.Second, "the terminal connected", func() bool { return strings.HasPrefix(ab("get", "text", "#keys"), "You have the keyboard") })
	kept("the Agent tab", "#term", waitRedraw)

	ab("open", portal+"/tasks/"+string(l.id)+"/box")
	shell("the Box tab", "#boxterm-main", waitRedraw)

	api := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(api+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("make Box api: %s", resp.Status)
	}
	waitHeldBox(t, l, "Mia", "api", func() bool { return heldSSHName(t, api, "api") == "api.moor" })
	ab("open", portal+"/boxes/api/shell")
	shell("the held Box's page", "#boxterm-main", func() {
		ab("eval", `htmx.trigger(document.querySelector('[hx-select="#boxlive"]'), "sse:box"), 0`)
	})
	del, err := http.NewRequest(http.MethodDelete, api+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, api, "api") == "-" })
	l.cancel(t)
}
