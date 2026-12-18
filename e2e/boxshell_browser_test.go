//go:build browser

package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A person opens the Box tab in a real headless Chrome through agent-browser and runs commands in a shell of their own
// in the task's Box, which follows the page's size. Leaving the tab ends the shell inside the Box. MOOR_E2E_SHOTS, when
// set, names the folder the screenshots go to.
func TestTheBoxTabRunsAShellInTheTasksBoxAndLeavingItEndsTheShell(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	session := "boxshell-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	page := asPerson(t, l.pt.addr, "Mia") + "/tasks/" + string(l.id)
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	screenText := func() string {
		var s string
		must(t, json.Unmarshal([]byte(ab("eval", `document.querySelector("#boxterm .xterm-rows").innerText`)), &s))
		return s
	}
	inBox := func() string { return mustRun(t, "docker", "exec", l.name("box"), "ps", "-eo", "args") }

	ab("set", "viewport", "1280", "800")
	ab("open", page+"/box")
	eventually(t, 30*time.Second, "the shell connected", func() bool { return strings.HasPrefix(ab("get", "text", "#boxkeys"), "Connected") })
	ab("click", "#boxterm")
	ab("keyboard", "type", "pwd; ls; echo $SHELL; stty size")
	ab("press", "Enter")
	eventually(t, 30*time.Second, "the commands' output", func() bool {
		s := screenText()
		return strings.Contains(s, "/workspace") && strings.Contains(s, "/bin/bash")
	})
	ab("screenshot", filepath.Join(shots, "box-shell.png"))

	ab("set", "viewport", "900", "600")
	ab("keyboard", "type", "stty size")
	ab("press", "Enter")
	sizes := regexp.MustCompile(`(?m)^\d+ \d+$`)
	eventually(t, 30*time.Second, "the shell's new size", func() bool {
		got := sizes.FindAllString(screenText(), -1)
		return len(got) == 2 && got[0] != got[1]
	})
	if k := ab("get", "text", "#boxkeys"); !strings.HasPrefix(k, "Connected") {
		t.Errorf("after the page's redraws the status line says %q", k)
	}
	ab("screenshot", filepath.Join(shots, "box-shell-resized.png"))
	if !strings.Contains(inBox(), "bash -l") {
		t.Fatalf("no login shell in the Box:\n%s", inBox())
	}

	ab("open", page+"/agent")
	eventually(t, 30*time.Second, "the shell ended in the Box", func() bool { return !strings.Contains(inBox(), "bash -l") })
	l.cancel(t)
}

// asPerson serves the portal at addr to a browser as person, websockets included, as the sign-in proxy in front of a
// portal does. A browser's own extra headers do not reach a websocket's handshake.
func asPerson(t *testing.T, addr, person string) string {
	t.Helper()
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(userHeader, person)
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
