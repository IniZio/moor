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
		must(t, json.Unmarshal([]byte(ab("eval", `document.querySelector("#boxterm-main .xterm-rows").innerText`)), &s))
		return s
	}
	inBox := func() string { return mustRun(t, "docker", "exec", l.name("box"), "ps", "-eo", "args") }

	ab("set", "viewport", "1280", "800")
	ab("open", page+"/box")
	eventually(t, 30*time.Second, "the shell connected", func() bool { return strings.HasPrefix(ab("get", "text", "#boxkeys"), "Connected") })
	ab("click", "#boxterm-main")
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

// The agent stand-in starts Boxes main and api. The Box tab lists both, a shell opens in each, and they are different
// containers. When the agent closes api, the pane says so while the list stays, and starting api again lists it
// running without opening a shell of its own accord. MOOR_E2E_SHOTS names the screenshots' folder, as above.
func TestTheBoxTabPicksAmongTheTasksBoxesAndSaysWhenThePickedOneCloses(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	tool := func(name string, args map[string]any) string {
		t.Helper()
		return callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), name, args)
	}
	for _, box := range []string{"main", "api"} {
		if out := tool("box_start", map[string]any{"name": box}); !strings.Contains(out, "ready") {
			t.Fatalf("box_start %s: %q", box, out)
		}
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	session := "boxpick-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	page := asPerson(t, l.pt.addr, "Mia") + "/tasks/" + string(l.id) + "/box"
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	text := func(js string) string {
		var s string
		must(t, json.Unmarshal([]byte(ab("eval", js)), &s))
		return s
	}
	hostnameIn := func(box string) string {
		t.Helper()
		eventually(t, 30*time.Second, "the shell in Box "+box+" connected", func() bool { return strings.HasPrefix(ab("get", "text", "#boxkeys"), "Connected to Box "+box) })
		ab("click", "#boxterm-"+box)
		ab("keyboard", "type", "echo host=$(hostname)")
		ab("press", "Enter")
		var host string
		eventually(t, 30*time.Second, "the hostname of Box "+box, func() bool {
			m := regexp.MustCompile(`(?m)^host=(\S+)`).FindStringSubmatch(text(`document.querySelector("#boxterm-` + box + ` .xterm-rows").innerText`))
			if m != nil {
				host = m[1]
			}
			return m != nil
		})
		ab("screenshot", filepath.Join(shots, "box-pick-"+box+".png"))
		return host
	}
	chips := func() string { return text(`document.querySelector("nav[aria-label=Boxes]").innerText`) }

	ab("set", "viewport", "1280", "800")
	ab("open", page)
	if got := chips(); !strings.Contains(got, "main") || !strings.Contains(got, "api") {
		t.Fatalf("the Box list reads %q", got)
	}
	mainHost := hostnameIn("main")
	ab("click", `nav[aria-label=Boxes] a[data-box=api]`)
	eventually(t, 30*time.Second, "the address keeping api", func() bool { return strings.HasSuffix(ab("get", "url"), "?box=api") })
	apiHost := hostnameIn("api")
	if mainHost == apiHost {
		t.Fatalf("both shells ran on host %s", mainHost)
	}
	if want := mustRun(t, "docker", "inspect", "-f", "{{.Config.Hostname}}", l.name("box-api")); strings.TrimSpace(want) != apiHost {
		t.Errorf("the api shell ran on %s, Box api is %s", apiHost, want)
	}

	if out := tool("box_stop", map[string]any{"name": "api"}); !strings.Contains(out, "stopped") {
		t.Fatalf("box_stop api: %q", out)
	}
	eventually(t, 60*time.Second, "the pane saying Box api closed", func() bool {
		return strings.Contains(text(`document.querySelector("section[aria-label='Box shell']").innerText`), "Box api closed.")
	})
	if got := chips(); !strings.Contains(got, "api") || !strings.Contains(got, "closed") || !strings.Contains(got, "running") {
		t.Errorf("after api closed the Box list reads %q", got)
	}
	ab("screenshot", filepath.Join(shots, "box-pick-api-closed.png"))

	if out := tool("box_start", map[string]any{"name": "api"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start api again: %q", out)
	}
	eventually(t, 60*time.Second, "the page saying api runs again", func() bool {
		return strings.Contains(text(`document.querySelector("section[aria-label='Box shell']").innerText`), "running again")
	})
	ab("screenshot", filepath.Join(shots, "box-pick-api-back.png"))
	ab("open", page+"?box=api")
	if host := hostnameIn("api"); host == "" {
		t.Fatal("picking api again opened no shell")
	}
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
