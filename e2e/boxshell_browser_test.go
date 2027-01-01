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
// in the task's Box, which follows the page's size. Going to Agent and back keeps the shell and what it printed; leaving
// the page ends it inside the Box. MOOR_E2E_SHOTS, when set, names the folder the screenshots go to.
func TestTheBoxTabRunsAShellThatOutlivesATabSwitchAndLeavingThePageEndsIt(t *testing.T) {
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
	eventually(t, 30*time.Second, "the shell connected", func() bool { return strings.HasPrefix(ab("get", "text", "#boxsays"), live) })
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
	if k := ab("get", "text", "#boxsays"); k != live {
		t.Errorf("after the page's redraws the status line says %q", k)
	}
	ab("screenshot", filepath.Join(shots, "box-shell-resized.png"))
	personShell := regexp.MustCompile(`(?m)^/bin/bash$`)
	if !personShell.MatchString(inBox()) {
		t.Fatalf("no session shell in the Box:\n%s", inBox())
	}

	shells := func() string { return mustRun(t, "docker", "exec", l.name("box"), "pgrep", "-f", "^/bin/bash$") }
	before := shells()
	ab("keyboard", "type", "echo still-here")
	ab("press", "Enter")
	eventually(t, 30*time.Second, "the marker's output", func() bool { return strings.Contains(screenText(), "\nstill-here") })
	ab("set", "viewport", "1280", "800")
	ab("click", "nav[aria-label=Task] a[data-tab=agent]")
	eventually(t, 10*time.Second, "the Agent tab shown", func() bool { return strings.HasSuffix(ab("get", "url"), "/agent") })
	if ab("is", "visible", "#boxterm-main") != "false" {
		t.Error("the Box shell still shows on the Agent tab")
	}
	ab("back")
	eventually(t, 10*time.Second, "the Box tab back", func() bool { return strings.HasSuffix(ab("get", "url"), "/box") })
	if !strings.Contains(screenText(), "\nstill-here") {
		t.Errorf("after Agent and back the shell reads:\n%s", screenText())
	}
	if k := ab("get", "text", "#boxsays"); k != live {
		t.Errorf("after Agent and back the status line says %q", k)
	}
	if after := shells(); after != before {
		t.Errorf("the login shell changed from %q to %q across the tab switch", before, after)
	}
	ab("screenshot", filepath.Join(shots, "box-shell-after-agent.png"))

	ab("open", page+"/agent")
	eventually(t, 30*time.Second, "the shell ended in the Box", func() bool { return !personShell.MatchString(inBox()) })
	l.cancel(t)
}

// The agent stand-in starts Boxes main and api. The Box well's strip has a tab for each, a shell opens in each, and they
// are different containers. When the agent closes api, the strip says so while the tabs stay, and once api runs again
// the strip offers a new shell, which opens without a reload. MOOR_E2E_SHOTS names the screenshots' folder, as above.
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
		eventually(t, 30*time.Second, "the shell in Box "+box+" connected", func() bool {
			return ab("get", "text", "#boxsays") == live && ab("is", "visible", "#boxterm-"+box) == "true"
		})
		ab("click", "#boxterm-"+box)
		ab("keyboard", "type", "echo host=$(hostname)")
		ab("press", "Enter")
		var host, screen string
		eventually(t, 30*time.Second, "the hostname of Box "+box, func() bool {
			screen = strings.ReplaceAll(text(`document.querySelector("#boxterm-`+box+` .xterm-rows").innerText`), "\u00a0", " ")
			m := regexp.MustCompile(`(?m)^host=(\S+)\n(.*[$#])`).FindStringSubmatch(screen)
			if m != nil {
				host = m[1]
			}
			return m != nil
		})
		// Keys typed as the shell starts go to it once, after its prompt: the line of the command starts with the prompt.
		if m := regexp.MustCompile(`(?m)^(.*)echo host=.*\nhost=\S+\n(.*[$#])`).FindStringSubmatch(screen); m == nil || m[1] != m[2]+" " {
			t.Errorf("the command's line does not start with the prompt:\n%s", screen)
		}
		ab("screenshot", filepath.Join(shots, "box-pick-"+box+".png"))
		return host
	}
	chips := func() string { return text(`document.querySelector("#boxwell nav[aria-label=Boxes]").innerText`) }

	ab("set", "viewport", "1280", "800")
	ab("open", page)
	if got := chips(); !strings.Contains(got, "main") || !strings.Contains(got, "api") {
		t.Fatalf("the Box list reads %q", got)
	}
	mainHost := hostnameIn("main")
	ab("click", `#boxwell nav[aria-label=Boxes] a[data-box=api]`)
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
	eventually(t, 60*time.Second, "the strip saying Box api closed", func() bool { return ab("get", "text", "#boxsays") == "Box api closed." })
	if got := chips(); !strings.Contains(got, "Box main") || !strings.Contains(got, "Box api") {
		t.Errorf("after api closed the strip's tabs read %q", got)
	}
	ab("screenshot", filepath.Join(shots, "box-pick-api-closed.png"))

	if out := tool("box_start", map[string]any{"name": "api"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start api again: %q", out)
	}
	eventually(t, 60*time.Second, "the strip offering a new shell", func() bool {
		return strings.HasPrefix(ab("get", "text", "#boxsays"), "Not connected: ") && ab("is", "visible", "#boxnew") == "true"
	})
	ab("screenshot", filepath.Join(shots, "box-pick-api-back.png"))
	ab("click", "#boxnew")
	if host := hostnameIn("api"); host == "" {
		t.Fatal("a new shell in api opened nowhere")
	}
	l.cancel(t)
}

// asPerson serves the portal at addr to a browser as person, websockets included, as the sign-in proxy in front of a
// portal does. A browser's own extra headers do not reach a websocket's handshake.
// live is what the Box well's strip says while a shell is open.
const live = "A shell of your own. It ends when you leave this page."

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
