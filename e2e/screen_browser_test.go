//go:build browser

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const longPage = `<!doctype html><title>moor screen check</title><body style="font:20px sans-serif;margin:24px">
<h1>Box screen check <span id=clock></span></h1>
<script>setInterval(()=>{clock.textContent=new Date().toISOString().slice(11,19)},1000);
for(let i=1;i<=3000;i++){const p=document.createElement('p');p.textContent='Line '+i+': the agent reads this page while a person watches the Screen tab.';document.body.appendChild(p)}</script>`

// sentBy reads how many bytes the runner's docker exec of the viewer in container has written: the Box's RFB bytes
// to the link, beside the viewer's few bytes to the Box.
func sentBy(t *testing.T, container string) int64 {
	t.Helper()
	pid := strings.Fields(mustRun(t, "pgrep", "-f", "exec -i "+container+" socat STDIO EXEC:x11vnc"))
	if len(pid) != 1 {
		t.Fatalf("viewer execs of %s: %q", container, pid)
	}
	io, err := os.ReadFile("/proc/" + pid[0] + "/io")
	must(t, err)
	for _, l := range strings.Split(string(io), "\n") {
		if v, ok := strings.CutPrefix(l, "wchar: "); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			must(t, err)
			return n
		}
	}
	t.Fatalf("no wchar in %s", io)
	return 0
}

// rates are three readings of bytes per second over windows of 5 s.
func rates(t *testing.T, container string) []string {
	t.Helper()
	var out []string
	for range 3 {
		before := sentBy(t, container)
		time.Sleep(5 * time.Second)
		out = append(out, fmt.Sprintf("%.1f KB/s", float64(sentBy(t, container)-before)/5/1000))
	}
	return out
}

// A person opens the Screen tab in a real headless Chrome while the agent's headed Chromium shows a page in the Box, and
// sees that Chromium inside the tab. The test reads the stream's rate with the page still and scrolling, and leaving the
// tab ends the viewer in the Box. MOOR_E2E_SHOTS names the folder the screenshots and rates go to.
func TestTheScreenTabShowsTheAgentsChromiumAndLeavingItEndsTheViewer(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	box := l.name("box")
	inBox := func(args ...string) string {
		t.Helper()
		env := []string{"exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", "-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", box}
		return mustRun(t, "docker", append(env, args...)...)
	}
	cmd := exec.Command("docker", "exec", "-i", box, "sh", "-c", "cat > /tmp/long.html")
	cmd.Stdin = strings.NewReader(longPage)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write the page: %v %s", err, out)
	}
	inBox("agent-browser", "open", "file:///tmp/long.html")
	window := inBox("agent-browser", "eval", "[outerWidth, outerHeight, innerWidth, innerHeight].join('x')")

	session := "screen-" + randHex(t, 4)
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
	ab("set", "viewport", "1600", "1000")
	ab("open", page+"/screen")
	eventually(t, 30*time.Second, "the strip watching", func() bool { return ab("get", "text", "#screensays") == "You are watching the agent's screen." })
	eventually(t, 30*time.Second, "one viewer in the Box", func() bool { return len(viewersIn(t, box)) == 1 })
	time.Sleep(3 * time.Second)
	ab("screenshot", filepath.Join(shots, "screen-tab.png"))
	still := rates(t, box)

	inBox("agent-browser", "eval", "setInterval(() => scrollBy(0, 40), 50); 'scrolling'")
	time.Sleep(time.Second)
	scrolling := rates(t, box)
	ab("screenshot", filepath.Join(shots, "screen-tab-scrolling.png"))
	report := fmt.Sprintf("agent window %s on a 1920x1080 display, local link\nstill: %s\nscrolling 800 px/s: %s\n", window, strings.Join(still, ", "), strings.Join(scrolling, ", "))
	t.Log(report)
	must(t, os.WriteFile(filepath.Join(shots, "screen-rates.txt"), []byte(report), 0o644))

	ab("click", "nav[aria-label=Task] a[data-tab=agent]")
	eventually(t, 30*time.Second, "the viewer ended in the Box once the tab hid", func() bool { return len(viewersIn(t, box)) == 0 })
	l.cancel(t)
}
