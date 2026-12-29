package docker

import (
	"context"
	"strings"
	"testing"
	"time"
)

// quietWindow covers Chromium's startup requests and its component updater's first check, a minute in.
const quietWindow = 2 * time.Minute

// localPage is served inside the Box on loopback, which Chromium never sends through a proxy.
const localPage = "http://127.0.0.1:8765/"

// TestBoxBrowserQuiet leaves the Box's Chromium on a local page for quietWindow, once through agent-browser and once
// started on the display with no flags of agent-browser's, as an agent showing a page on the screen does. The Box
// egress proxy must refuse nothing: every outside request in that time would be the browser's own.
func TestBoxBrowserQuiet(t *testing.T) {
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "quiet", Run: 1, Gen: 1}
	portal, blocked := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	serve := "mkdir -p /tmp/page && echo '<title>local</title>ok' >/tmp/page/index.html && " +
		"(setsid python3 -m http.server 8765 --bind 127.0.0.1 -d /tmp/page </dev/null >/dev/null 2>&1 &) && sleep 2 && chromium --version"
	if out, err := inBox(d, key.Task, serve); err != nil {
		t.Fatalf("serve the local page: %v: %s", err, out)
	} else {
		t.Log(out)
	}
	start := time.Now()
	if out, err := inBox(d, key.Task, "agent-browser open "+localPage+" && agent-browser get title"); err != nil || !strings.HasSuffix(out, "local") {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	if out, err := inBox(d, key.Task, "(setsid chromium --no-sandbox "+localPage+" </dev/null >/tmp/chromium.log 2>&1 &)"); err != nil {
		t.Fatalf("start chromium: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "pkill -f 'chromium --no-sandbox'; cat /tmp/chromium.log") }()
	if out, err := inBox(d, key.Task, "ps -o args= -C chromium | grep -v -- --type= || :"); err == nil {
		t.Logf("browsers:\n%s", out)
	}
	seen := 0
	for time.Since(start) < quietWindow {
		time.Sleep(5 * time.Second)
		blocked.mu.Lock()
		for _, h := range blocked.hosts[seen:] {
			t.Logf("%s after %s", h, time.Since(start).Round(5*time.Second))
		}
		seen = len(blocked.hosts)
		blocked.mu.Unlock()
	}
	if seen != 0 {
		t.Errorf("the browser asked %d times for hosts the Box does not allow, want none: %q", seen, blocked.hosts)
	}
}
