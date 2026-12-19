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

// A person with no anthropic key presses Start twice in a row on the Tasks page. Start turns busy on the first press, the
// second sends nothing, and the refusal's toast clears the busy form so Start can be pressed again.
func TestStartIsBusyWhileItsRequestIsOutAndClearsOnARefusal(t *testing.T) {
	dir := t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir, "-installed", "example-org/shop-web")
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	pt.saveSettings(t, strings.Replace(modelDoc+appCredentials(fakeURL), "harness: standin", "harness: claude", 1), appSecrets(t, keyFile))
	session := "busystart-" + randHex(t, 4)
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
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/tasks")
	ab("fill", "#newtask textarea[name=prompt]", "Fix the broken links")
	var pressed struct {
		Busy  string `json:"busy"`
		Glyph bool   `json:"glyph"`
		Sent  int    `json:"sent"`
	}
	must(t, json.Unmarshal([]byte(ab("eval", `(() => {
		let sent = 0;
		document.addEventListener("htmx:beforeRequest", () => sent++);
		const start = document.querySelector("#sfoot [type=submit]");
		start.click();
		const busy = start.getAttribute("aria-busy"), glyph = start.lastElementChild?.dataset.glyph === "status-run";
		start.click();
		return {busy, glyph, sent};
	})()`)), &pressed))
	if pressed.Busy != "true" || !pressed.Glyph || pressed.Sent != 1 {
		t.Errorf("after two presses Start reads aria-busy %q with the glyph %v and sent %d requests, want true, true and 1", pressed.Busy, pressed.Glyph, pressed.Sent)
	}
	toast := func() string {
		var s string
		must(t, json.Unmarshal([]byte(ab("eval", `document.querySelector("#notes:popover-open .os-toast-text")?.textContent ?? ""`)), &s))
		return s
	}
	if !waitFor(10*time.Second, func() bool { return strings.HasPrefix(toast(), "Not started:") }) {
		t.Fatalf("the toast shown reads %q, want the refusal", toast())
	}
	if left := ab("eval", `(() => { const s = document.querySelector("#sfoot [type=submit]"); return [s.getAttribute("aria-busy"), s.getAttribute("aria-disabled"), s.querySelectorAll(".os-button-glyph").length].join(" ") })()`); left != `"  0"` {
		t.Errorf("after the refusal Start keeps aria-busy, aria-disabled and glyphs %s, want none", left)
	}
}
