package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// heldDesktop is how long the desktop of TestABoxIsReadyOnlyOnceItsDesktopIsDrawn stays held once the Box's
// inner Docker answers: well past the second a ready that waits for Docker alone takes from there.
const heldDesktop = 10 * time.Second

// A Box whose desktop starts only on the test's word is ready, by Up's return, only once the desktop is drawn: the
// browser the agent opens at that moment fills the display above the panel and a click on it counts.
func TestABoxIsReadyOnlyOnceItsDesktopIsDrawn(t *testing.T) {
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "rdy", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	box := d.name(key.Task, string(Box))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for ctx.Err() == nil && exec.CommandContext(ctx, "docker", "exec", box, "docker", "--host", "unix:///run/user/"+BoxUID+"/docker.sock", "version").Run() != nil {
			time.Sleep(200 * time.Millisecond)
		}
		select {
		case <-ctx.Done():
		case <-time.After(heldDesktop):
			_ = exec.CommandContext(ctx, "docker", "exec", box, "touch", "/tmp/desktop-go").Run()
		}
	}()
	if err := d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Images: Images{Box: heldDesktopImage(t, cfg.Prefix)}}); err != nil {
		t.Fatalf("up: %v", err)
	}
	if out, err := inBox(d, key.Task, "agent-browser open '"+clickPage+"' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	got, err := inBox(d, key.Task, "agent-browser eval '[screenX, screenY, outerWidth, outerHeight].join()'")
	if got = strings.Trim(got, `"`); err != nil || got != "0,0,1920,1040" {
		t.Errorf("the browser opened as the Box came up is at x, y, width and height %q (%v), want 0,0,1920,1040: the whole display above the panel", got, err)
	}
	v := view(t, d, key.Task)
	v.click(1800, 1000)
	_ = v.Close()
	clicked(t, d, key.Task, "1")
}

// heldDesktopImage is the Box image whose desktop starts once /tmp/desktop-go exists.
func heldDesktopImage(t *testing.T, prefix string) string {
	t.Helper()
	dir := t.TempDir()
	df := "FROM " + testImages.Box + "\nRUN mv /usr/local/bin/box-desktop /usr/local/bin/box-desktop-now && printf '%s\\n' '#!/bin/sh' " +
		"'until [ -e /tmp/desktop-go ]; do sleep 0.1; done' 'exec box-desktop-now' >/usr/local/bin/box-desktop && chmod 755 /usr/local/bin/box-desktop\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o644); err != nil {
		t.Fatal(err)
	}
	name := prefix + "-box:held-desktop"
	sh(t, "docker", "build", "-q", "-t", name, dir)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", "-f", name).CombinedOutput() })
	return name
}
