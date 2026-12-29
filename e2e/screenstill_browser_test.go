//go:build browser

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// screenRecorder runs in the task page before its scripts, takes moveBefore away as Safari lacks it, and keeps a list
// of what happened: each redraw, each address the Screen tab asked for its viewer, and each frame added, removed or
// loaded. A frame with no origin gets no init script, so the viewer's websocket shows in the Box's x11vnc starts instead.
const screenRecorder = `(() => {
  if (window.top !== window) return;
  for (const p of [Element.prototype, Document.prototype, DocumentFragment.prototype]) delete p.moveBefore;
  window.__rec = [];
  const rec = (...e) => window.__rec.push([Date.now(), ...e]);
  const fetched = window.fetch;
  window.fetch = (u, o) => {
    if (String(u).includes('/box-screen/address')) rec('address asked');
    return fetched(u, o);
  };
  document.addEventListener('htmx:afterSwap', () => rec('page swapped'));
  const frame = (f) => (f.classList.contains('mo-result-frame') ? 'result frame' : 'frame');
  const framesIn = (n) => (n.nodeName === 'IFRAME' ? [n] : n.querySelectorAll ? [...n.querySelectorAll('iframe')] : []);
  document.addEventListener('load', (e) => { if (e.target.nodeName === 'IFRAME') rec(frame(e.target) + ' load'); }, true);
  const watch = () => new MutationObserver((ms) => { for (const m of ms) {
    m.removedNodes.forEach((n) => framesIn(n).forEach((f) => rec(frame(f) + ' removed')));
    m.addedNodes.forEach((n) => framesIn(n).forEach((f) => rec(frame(f) + ' added')));
  } }).observe(document, { subtree: true, childList: true });
  if (document.documentElement) watch(); else addEventListener('DOMContentLoaded', watch);
})();`

// A person watches, in a browser without moveBefore as Safari is, a Box whose display shows one still picture for a
// minute while the task runs on and the stream redraws its page. The viewer stays: its frame loads once, asks for no new
// address, and one x11vnc serves it the whole minute; the task's result frame, kept on the page, loads once too. MOOR_E2E_SHOTS names the folder the record goes to.
func TestTheScreenTabHoldsOneViewerOverAStillMinuteWithoutMoveBefore(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, l.pt.dsn)
	must(t, err)
	_, err = conn.Exec(ctx, "UPDATE tasks SET review_prompt = 'Look it over' WHERE id = $1", string(l.id))
	_ = conn.Close(ctx)
	must(t, err)
	_, err = l.svc.Publish(ctx, l.id, task.PublishInput{Line: "The page", EntryURL: "http://" + l.pt.addr + "/results/" + string(l.id) + "/1", Digest: "d1", Page: []byte("<h1>Result</h1>")})
	must(t, err)
	if !taskIs(t, l.db, l.id, domain.Running)() {
		t.Fatal("the task left running on its first result, so its page would not be redrawn")
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	box := l.name("box")
	session := "still-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	page := asPerson(t, l.pt.addr, "Mia") + "/tasks/" + string(l.id) + "/screen"
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	script := filepath.Join(t.TempDir(), "recorder.js")
	must(t, os.WriteFile(script, []byte(screenRecorder), 0o644))
	ab("open", "--init-script", script, "about:blank")
	ab("set", "viewport", "1600", "1000")
	ab("open", page)
	eventually(t, 30*time.Second, "one viewer in the Box", func() bool { return len(viewersIn(t, box)) == 1 })
	eventually(t, 30*time.Second, "the result frame on the page", func() bool {
		return ab("eval", "document.querySelectorAll('iframe.mo-result-frame').length") == "1"
	})
	still := recordViewer(t, ab, box, time.Minute)
	must(t, os.WriteFile(filepath.Join(shots, "still-minute.txt"), []byte(still.report), 0o644))
	inBox := []string{"exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", "-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", box}
	cmd := exec.Command("docker", "exec", "-i", box, "sh", "-c", "cat > /tmp/long.html")
	cmd.Stdin = strings.NewReader(longPage)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write the page: %v %s", err, out)
	}
	mustRun(t, "docker", append(inBox, "agent-browser", "open", "file:///tmp/long.html")...)
	moving := recordViewer(t, ab, box, 30*time.Second)
	must(t, os.WriteFile(filepath.Join(shots, "clock-half-minute.txt"), []byte(moving.report), 0o644))
	for _, f := range []string{l.pt.p.log, l.runner.p.log} {
		if b, err := os.ReadFile(f); err == nil {
			must(t, os.WriteFile(filepath.Join(shots, filepath.Base(f)), b, 0o644))
		}
	}
	t.Logf("still minute: %v, %d x11vnc starts; clock: %v, %d x11vnc starts", still.count, still.starts, moving.count, moving.starts)
	if still.count["page swapped"] == 0 {
		t.Fatalf("the page was not redrawn in the minute, so the minute proves nothing: %v", still.count)
	}
	if n := still.count["frame load"] + still.count["frame removed"] + still.count["address asked"]; n > 0 || still.starts != 1 {
		t.Errorf("over a still minute with %d redraws the viewer was torn down: %v, %d x11vnc starts", still.count["page swapped"], still.count, still.starts)
	}
	if n := still.count["result frame load"] + still.count["result frame removed"]; n > 0 {
		t.Errorf("over a still minute with %d redraws the result frame was reloaded: %v", still.count["page swapped"], still.count)
	}
	l.cancel(t)
}

// viewerRecord is what the page recorded over a span: each entry, a count of each kind, and how many x11vnc starts the
// Box showed, read every 2 s.
type viewerRecord struct {
	report string
	count  map[string]int
	starts int
}

func recordViewer(t *testing.T, ab func(...string) string, box string, span time.Duration) viewerRecord {
	t.Helper()
	start := time.Now()
	var vnc []string
	starts := map[string]bool{}
	for time.Since(start) < span {
		s := strings.Join(viewerStarts(t, box), "; ")
		starts[s] = true
		vnc = append(vnc, fmt.Sprintf("%5.1fs %s", time.Since(start).Seconds(), s))
		time.Sleep(2 * time.Second)
	}
	var rec [][]any
	must(t, json.Unmarshal([]byte(unquoted(t, ab("eval", "JSON.stringify(window.__rec)"))), &rec))
	var lines []string
	count := map[string]int{}
	for _, e := range rec {
		at := time.UnixMilli(int64(e[0].(float64)))
		if at.Before(start) {
			continue
		}
		lines = append(lines, at.UTC().Format("15:04:05.000")+" "+fmt.Sprint(e[1:]...))
		count[fmt.Sprint(e[1])]++
	}
	return viewerRecord{report: "page and frame, UTC:\n" + strings.Join(lines, "\n") + "\n\nx11vnc in the Box every 2 s (pid, start):\n" + strings.Join(vnc, "\n") + "\n", count: count, starts: len(starts)}
}

// viewerStarts is the pid and start time of each x11vnc in container.
func viewerStarts(t *testing.T, container string) []string {
	t.Helper()
	var out []string
	for _, l := range strings.Split(mustRun(t, "docker", "exec", container, "ps", "-eo", "pid=,lstart=,args="), "\n") {
		if f := strings.Fields(l); len(f) > 6 && f[6] == "x11vnc" {
			out = append(out, strings.Join(f[:6], " "))
		}
	}
	return out
}

func unquoted(t *testing.T, s string) string {
	t.Helper()
	var v string
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	return v
}
