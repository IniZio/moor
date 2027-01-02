//go:build browser

package e2e

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// htmxBusy matches what htmx marks until it settles a swap. It binds the swapped-in elements only then, so a press
// before that lands on an element with no behaviour yet.
const htmxBusy = `.htmx-added, .htmx-settling, .htmx-swapping, .htmx-request`

// presses are the agent-browser commands that act on the page, which wait for htmx to settle it first.
var presses = map[string]bool{"click": true, "press": true, "fill": true, "keyboard": true}

// termLogProbe is the init script every session loads: it records each add and remove of the terminal elements, with
// a stack, and the last stream messages and swaps, so a failed run says what took a terminal off the page.
//
//go:embed termlog_probe.js
var termLogProbe string

// agentBrowser drives the agent-browser session, closed when t ends, with flags after the session name.
func agentBrowser(t *testing.T, session string, flags ...string) func(args ...string) string {
	t.Helper()
	probe := filepath.Join(t.TempDir(), "termlog_probe.js")
	if err := os.WriteFile(probe, []byte(termLogProbe), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := append([]string{"agent-browser", "--session", session, "--init-script", probe}, flags...)
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	keepWhatBrowserSaw(t, session)
	return func(args ...string) string {
		t.Helper()
		return agentBrowserRun(t, cmd, args...)
	}
}

// agentBrowserRun runs one agent-browser command line, cmd then args, and fails t when it fails.
func agentBrowserRun(t *testing.T, cmd []string, args ...string) string {
	t.Helper()
	if len(args) > 0 && presses[args[0]] {
		agentBrowserRun(t, cmd, "wait", "--fn", `!document.querySelector("`+htmxBusy+`")`)
	}
	out, err := exec.Command(cmd[0], append(cmd[1:len(cmd):len(cmd)], args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", strings.Join(cmd, " "), args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// sawProbes are the page facts a failed press is read against: where the page is, whether it is shown and focused,
// and what each terminal on it printed.
var sawProbes = [][2]string{
	{"url", "location.href"},
	{"visibility", "document.visibilityState"},
	{"focus", "String(document.hasFocus())"},
	{"strips", `[...document.querySelectorAll(".mo-term-keys")].map(e => e.id + ": " + e.innerText).join("\n")`},
	{"terminals", `[...document.querySelectorAll(".xterm-rows")].map(e => e.id + ": " + e.innerText).join("\n")`},
	{"term log", `JSON.stringify(window.__termLog || JSON.parse(sessionStorage.getItem("__termLog") || "null") || "probe not installed")`},
	{"stream log", `JSON.stringify(window.__sseLog || JSON.parse(sessionStorage.getItem("__sseLog") || "null") || "probe not installed")`},
}

// keepWhatBrowserSaw, when t fails, prints the session's page facts, tabs and console and saves its screenshot. It is
// registered after the session's close, so it runs first, and it never fails t itself. A test starts its asPerson proxy
// before its session, so the proxy is still there for the pages it reads.
func keepWhatBrowserSaw(t *testing.T, session string) {
	t.Helper()
	shots := shotsDir(t)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ab := func(args ...string) string {
			out, err := runCmd("timeout", append([]string{"20", "agent-browser", "--session", session}, args...)...)
			if err != nil {
				out += " (" + err.Error() + ")"
			}
			return strings.TrimSpace(out)
		}
		var b strings.Builder
		for _, p := range sawProbes {
			b.WriteString(p[0] + ": " + ab("eval", p[1]) + "\n")
		}
		b.WriteString("tabs:\n" + ab("tab", "list") + "\nconsole:\n" + ab("console") + "\nerrors:\n" + ab("errors"))
		shot := filepath.Join(shots, strings.ReplaceAll(t.Name(), "/", "_")+"-fail.png")
		t.Logf("what the browser saw (session %s), screenshot %s:\n%s\n%s", session, shot, b.String(), ab("screenshot", shot))
	})
}
