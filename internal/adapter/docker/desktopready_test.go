package docker

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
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
	held := make(chan error, 1)
	go func() {
		for ctx.Err() == nil && exec.CommandContext(ctx, "docker", "exec", box, "docker", "--host", "unix:///run/user/"+BoxUID+"/docker.sock", "version").Run() != nil {
			time.Sleep(200 * time.Millisecond)
		}
		wait, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		held <- d.waitPart(wait, box, probe(Box))
		select {
		case <-ctx.Done():
		case <-time.After(heldDesktop):
			_ = exec.CommandContext(ctx, "docker", "exec", box, "touch", "/tmp/desktop-go").Run()
		}
	}()
	if err := d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Images: Images{Box: heldDesktopImage(t, cfg.Prefix)}}); err != nil {
		t.Fatalf("up: %v", err)
	}
	namesTheDesktop(t, <-held)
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

// namesTheDesktop checks that the not-ready error of a Box whose inner Docker answers and whose desktop is held says the desktop is missing.
func namesTheDesktop(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "desktop-ready is missing") {
		t.Errorf("the not-ready error of a Box with its desktop held says %v, want it to name the missing desktop", err)
	}
}

// heldDesktopImage is the Box image whose desktop starts once /tmp/desktop-go exists.
func heldDesktopImage(t *testing.T, prefix string) string {
	t.Helper()
	return boxImageWith(t, prefix, "held-desktop", "mv /usr/local/bin/box-desktop /usr/local/bin/box-desktop-now && printf '%s\\n' '#!/bin/sh' "+
		"'until [ -e /tmp/desktop-go ]; do sleep 0.1; done' 'exec box-desktop-now' >/usr/local/bin/box-desktop && chmod 755 /usr/local/bin/box-desktop")
}

// A Box whose display answers late, as Xvfb does on a loaded machine, is ready with its desktop drawn: a desktop
// started before its display would have no window manager for the Box's life.
func TestABoxWhoseDisplayComesLateIsReadyWithItsDesktop(t *testing.T) {
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "late", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	image := boxImageWith(t, cfg.Prefix, "late-display", "printf '%s\\n' '#!/bin/sh' 'sleep 8' 'exec /usr/bin/Xvfb \"$@\"' >/usr/local/bin/Xvfb && chmod 755 /usr/local/bin/Xvfb")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Images: Images{Box: image}}); err != nil {
		t.Fatalf("up: %v", err)
	}
	if out, err := inBox(d, key.Task, "agent-browser open '"+clickPage+"' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	got, err := inBox(d, key.Task, "agent-browser eval '[screenX, screenY, outerWidth, outerHeight].join()'")
	if got = strings.Trim(got, `"`); err != nil || got != "0,0,1920,1040" {
		t.Errorf("the browser of a Box whose display came late is at x, y, width and height %q (%v), want 0,0,1920,1040: the whole display above the panel", got, err)
	}
}

// boxImageWith is the Box image tagged tag with one more RUN line, removed when the test ends.
func boxImageWith(t *testing.T, prefix, tag, run string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM "+testImages.Box+"\nRUN "+run+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := prefix + "-box:" + tag
	sh(t, "docker", "build", "-q", "-t", name, dir)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", "-f", name).CombinedOutput() })
	return name
}

// A Box with a dragged desktop icon, stopped and started again, is ready: idesk keeps the icon where it was dropped.
func TestABoxWithAMovedIconIsReadyAfterAStop(t *testing.T) {
	d, key, box := desktopBox(t, "icon")
	const lnk = "/home/rootless/.idesktop/Browser.lnk"
	before := sh(t, "docker", "exec", box, "cat", lnk)
	moveBrowserIcon(t, d, key)
	after := sh(t, "docker", "exec", box, "cat", lnk)
	if slices.Contains(rootWindows(t, box), "48x48+36+114") || before == after {
		t.Fatalf("the Browser icon did not move: %q, then %q", before, after)
	}
	ctx := context.Background()
	if err := d.StopBox(ctx, key, domain.MainBox); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if got, err := d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil || got != domain.BoxStartedFromStop {
		t.Fatalf("start: %v, %v", got, err)
	}
}

// A Box whose panel the agent closed is still ready, as Up probes a running Box again when a runner restarts.
func TestABoxWhosePanelIsGoneIsStillReady(t *testing.T) {
	_, _, box := desktopBox(t, "panel")
	sh(t, "docker", "exec", box, "pkill", "-x", "tint2")
	for range 40 {
		if err := exec.Command("docker", "exec", "-e", "DISPLAY=:0", box, "xwininfo", "-name", "tint2").Run(); err != nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if out, err := exec.Command("docker", "exec", box, "box-ready").CombinedOutput(); err != nil {
		t.Errorf("box-ready after the panel was closed: %v: %s", err, out)
	}
}

func desktopBox(t *testing.T, task string) (*Docker, Key, string) {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: domain.TaskID(task), Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	box := d.name(key.Task, string(Box))
	waitForIcons(t, box)
	return d, key, box
}

// waitForIcons waits up to 30 s for idesk to draw the desktop icons, which a ready Box does not wait for: a drag or a
// double-click on a slow machine would hit the bare desktop. It fails nothing, so a test that checks the icons reports them.
func waitForIcons(t *testing.T, box string) {
	t.Helper()
	for range 120 {
		if len(missingIcons(rootWindows(t, box))) == 0 {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// moveBrowserIcon drags the Browser icon, centred at 60, 138, to 424, 524 as a person does: idesk starts locked, so
// control and a right double-click unlock it, and the icon follows a held left button until a click ends the drag.
func moveBrowserIcon(t *testing.T, d *Docker, key Key) {
	t.Helper()
	const x, y, toX, toY = 60, 138, 424, 524
	v := view(t, d, key.Task)
	defer func() { _ = v.Close() }()
	const control = 0xffe3
	v.pointer(0, x, y)
	v.key(control, true)
	for _, mask := range []byte{4, 0, 4, 0} {
		v.pointer(mask, x, y)
	}
	v.key(control, false)
	v.pointer(1, x, y)
	time.Sleep(time.Second)
	for i := uint16(1); i <= 4; i++ {
		v.pointer(1, x+(toX-x)*i/4, y+(toY-y)*i/4)
		time.Sleep(200 * time.Millisecond)
	}
	v.pointer(0, toX, toY)
	v.pointer(1, toX, toY)
	v.pointer(0, toX, toY)
}

func (v *viewer) pointer(mask byte, x, y uint16) {
	v.send(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{5, mask}, x), y))
	v.settle()
}

func (v *viewer) key(keysym uint32, down bool) {
	var d byte
	if down {
		d = 1
	}
	v.send(binary.BigEndian.AppendUint32([]byte{4, d, 0, 0}, keysym))
	v.settle()
}
