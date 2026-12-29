package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// phoneImage is the image the Box's phone command pulls when nothing overrides it.
const phoneImage = "ghcr.io/inizio/moor-phone:"

func TestThePhoneCommandPullsTheImageVersionThePhoneImageCarries(t *testing.T) {
	cmd, err := os.ReadFile(filepath.Join("..", "..", "..", "images", "box", "phone"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := os.ReadFile(filepath.Join("..", "..", "..", "images", "phone", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	if want := phoneImage + strings.TrimSpace(string(version)) + "}"; !strings.Contains(string(cmd), want) {
		t.Errorf("images/box/phone does not default to %q, the version images/phone/VERSION gives", want)
	}
}

// TestBoxPhone starts one Box and one phone in it and drives the phone as the agent does, with the phone command
// from the agent's shell: a first start, an app and a file kept across a hard kill, a clean stop resumed, and a saved
// state that will not load.
func TestBoxPhone(t *testing.T) {
	cfg := adapter(t)
	if _, err := os.Stat("/dev/kvm"); err != nil {
		t.Skipf("this host has no /dev/kvm (%v), and the phone's emulator runs only on KVM", err)
	}
	buildPhoneImage(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "phone", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	p := phoneBox{t: t, d: d, task: key.Task, box: d.name(key.Task, string(Box))}
	p.load(image("phone"), phoneImage+"1")
	if out, err := inBox(d, key.Task, "agent-browser open 'data:text/html,browser' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	p.browserFills("before the phone")

	p.up("first start")
	p.says("phone up", "phone ready in 0 s: already running")
	p.says("phone adb shell getprop ro.build.version.sdk", "36")
	if anim := p.run("phone adb shell settings get global window_animation_scale"); anim != "0" && anim != "0.0" {
		t.Errorf("window animations are %q after the first start, want 0", anim)
	}
	p.besideTheBrowser()
	t.Logf("the phone holds %s", p.run("docker stats --no-stream --format '{{.MemUsage}}' moor-phone"))

	apk := p.run("phone adb shell pm path " + keptApp + " | sed -n 's/^package://p' | head -1")
	p.run("cd /workspace && phone adb pull " + apk + " /workspace/kept.apk >/dev/null && phone install /workspace/kept.apk")
	p.run("phone adb shell 'echo kept >/sdcard/Download/kept.txt && sync'")
	p.kept("after the install")

	p.run("docker kill moor-phone >/dev/null")
	p.up("cold start, its data kept: it stopped without phone down")
	p.kept("after a hard kill")

	p.says("phone down", "phone down: its state is saved; the next phone up resumes it")
	p.browserFills("with the phone down")
	p.up("from its saved state")
	p.kept("after a clean stop")

	p.run("phone down >/dev/null && docker run --rm --entrypoint truncate -v moor-phone-avd:/root/.android " + phoneImage + "1 " +
		"-s 1M /root/.android/avd/moor.avd/snapshots/default_boot/ram.bin")
	p.up("cold start, its data kept: the saved state did not load: ")
	p.kept("after a saved state that did not load")
}

// buildPhoneImage builds images/phone under the tag make test-docker removes when it ends, unless the host has it.
// Only this test needs the 4.6 GB image, so make images leaves it out of the build every Docker test shard pays for.
func buildPhoneImage(t *testing.T) {
	t.Helper()
	if exec.Command("docker", "image", "inspect", image("phone")).Run() == nil {
		return
	}
	start := time.Now()
	sh(t, "docker", "build", "-q", "--network", "host", "-t", image("phone"), filepath.Join("..", "..", "..", "images", "phone"))
	t.Logf("built %s in %s", image("phone"), time.Since(start).Round(time.Second))
}

// keptApp is an app of the system image whose own APK the test installs again, so the install lands in /data.
const keptApp = "com.android.gallery3d"

// phoneBox is the started Box TestBoxPhone drives.
type phoneBox struct {
	t    *testing.T
	d    *Docker
	task domain.TaskID
	box  string
}

func (p phoneBox) run(script string) string {
	p.t.Helper()
	out, err := inBox(p.d, p.task, script)
	if err != nil {
		p.t.Fatalf("%s: %v: %s", script, err, out)
	}
	return out
}

// load copies the phone image built on the host into the Box's own Docker under the name the phone command pulls.
func (p phoneBox) load(built, as string) {
	p.t.Helper()
	start := time.Now()
	save := exec.Command("docker", "save", built)
	load := exec.Command("docker", "exec", "-i", p.box, "sh", "-c", "docker -H unix:///run/user/$(id -u)/docker.sock load -q")
	pipe, err := save.StdoutPipe()
	if err != nil {
		p.t.Fatal(err)
	}
	load.Stdin = pipe
	if err := save.Start(); err != nil {
		p.t.Fatal(err)
	}
	if out, err := load.CombinedOutput(); err != nil {
		p.t.Fatalf("load %s into the Box: %v: %s", built, err, out)
	}
	if err := save.Wait(); err != nil {
		p.t.Fatalf("docker save %s: %v", built, err)
	}
	p.run("docker tag " + built + " " + as)
	p.t.Logf("loaded %s into the Box in %s", built, time.Since(start).Round(time.Second))
}

var ready = regexp.MustCompile(`^phone ready in (\d+) s: (.*)$`)

// up runs phone up and checks the kind of start it names, logging its seconds beside the host's load.
func (p phoneBox) up(kind string) {
	p.t.Helper()
	out := p.run("phone up")
	m := ready.FindStringSubmatch(out)
	if m == nil || !strings.HasPrefix(m[2], kind) {
		p.t.Fatalf("phone up said %q, want a ready line for %q", out, kind)
	}
	load, _ := os.ReadFile("/proc/loadavg")
	p.t.Logf("%s: %s s, host load %s", m[2], m[1], strings.Join(strings.Fields(string(load))[:3], " "))
}

// kept checks that the reinstalled app still runs from /data and the file written to the phone's storage is there.
func (p phoneBox) kept(when string) {
	p.t.Helper()
	if path := p.run("phone adb shell pm path " + keptApp); !strings.Contains(path, "/data/app/") {
		p.t.Errorf("%s the app's path is %q, want the install in /data/app", when, path)
	}
	if got := p.run("phone adb shell cat /sdcard/Download/kept.txt"); got != "kept" {
		p.t.Errorf("%s the phone's file reads %q, want kept", when, got)
	}
}

func (p phoneBox) says(script, want string) {
	p.t.Helper()
	if got := p.run(script); got != want {
		p.t.Errorf("%s said %q, want %q", script, got, want)
	}
}

func (p phoneBox) browserFills(when string) {
	p.t.Helper()
	if w := p.browserWidth(); w != 1920 {
		p.t.Errorf("%s the browser is %d wide, want the whole display, 1920", when, w)
	}
}

func (p phoneBox) browserWidth() int {
	p.t.Helper()
	w, err := strconv.Atoi(p.run("agent-browser eval 'window.outerWidth'"))
	if err != nil {
		p.t.Fatal(err)
	}
	return w
}

// window is a window's place on the display as xwininfo prints it: width, height and absolute x, y.
type window struct{ w, h, x, y int }

var windowLine = regexp.MustCompile(`(\d+)x(\d+)\+-?\d+\+-?\d+ +\+(-?\d+)\+(-?\d+)$`)

// besideTheBrowser finds the phone's window on the display and checks that it and the browser are both whole and do
// not overlap, then saves a picture of the display where MOOR_TEST_SHOT_DIR names a folder.
func (p phoneBox) besideTheBrowser() {
	p.t.Helper()
	var phone window
	for l := range strings.Lines(p.run("docker exec moor-phone xwininfo -root -tree")) {
		if m := windowLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil && strings.Contains(l, `"Android Emulator - moor:`) {
			phone = window{atoi(m[1]), atoi(m[2]), atoi(m[3]), atoi(m[4])}
		}
	}
	browser := p.browserWidth()
	if phone.w == 0 || browser > phone.x || phone.x+phone.w > 1920 || phone.y+phone.h > 1080 || browser < 1200 {
		p.t.Errorf("the browser is %d wide and the phone's window %+v, want the browser left and the phone right, both whole on 1920x1080", browser, phone)
	}
	if dir := os.Getenv("MOOR_TEST_SHOT_DIR"); dir != "" {
		p.run("ffmpeg -loglevel error -y -f x11grab -video_size 1920x1080 -i :0 -frames:v 1 /tmp/phone.png")
		shot := filepath.Join(dir, "box-phone.png")
		sh(p.t, "docker", "cp", p.box+":/tmp/phone.png", shot)
		p.t.Logf("the display with the phone: %s", shot)
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
