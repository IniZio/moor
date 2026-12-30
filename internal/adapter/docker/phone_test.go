package docker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// phoneImage is the image the Box's phone command pulls when nothing overrides it.
const phoneImage = "ghcr.io/inizio/moor-phone:"

func phoneVersion(t *testing.T) string {
	t.Helper()
	version, err := os.ReadFile(filepath.Join("..", "..", "..", "images", "phone", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(version))
}

func TestThePhoneCommandPullsTheImageVersionThePhoneImageCarries(t *testing.T) {
	cmd, err := os.ReadFile(filepath.Join("..", "..", "..", "images", "box", "phone"))
	if err != nil {
		t.Fatal(err)
	}
	if want := phoneImage + phoneVersion(t) + "}"; !strings.Contains(string(cmd), want) {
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
	tag := phoneImage + phoneVersion(t)
	p.load(image("phone"), tag)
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
	p.takesBackTheRightEdge()
	t.Logf("the phone holds %s", p.run("docker stats --no-stream --format '{{.MemUsage}}' moor-phone"))

	p.keep()
	p.kept("after the install")
	p.leftAsItIs()
	p.windowsOverThePhone()

	p.says("phone down", "phone down: its state is saved; the next phone up resumes it")
	p.browserFills("with the phone down")
	p.up("from its saved state")
	p.kept("after a clean stop")

	p.busyBox(key)

	p.run("phone down >/dev/null && docker run --rm --entrypoint truncate -v moor-phone-avd:/root/.android " + tag + " " +
		"-s 1M /root/.android/avd/moor.avd/snapshots/default_boot/ram.bin")
	p.up("cold start, its data kept: the saved state did not load: ")
	p.kept("after a saved state that did not load")
}

// buildPhoneImage builds images/phone under the tag make test-docker removes when it ends, unless the host has it.
// Only this test needs the 4.6 GB image, so only the make test-docker run that holds it builds it beside the others.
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
	if out, err := inBox(p.d, p.task, "phone adb shell ls /sdcard/Download"); err != nil {
		p.t.Errorf("right after phone up said ready (%s) the phone's storage did not answer: %v: %s", m[2], err, out)
	}
	p.draws(m[2])
}

// busyBox holds the restarted Box to 2 CPUs with two busy threads in it, where swiftshader_indirect hung System UI.
func (p phoneBox) busyBox(key Key) {
	p.t.Helper()
	ctx := context.Background()
	p.says("phone down", "phone down: its state is saved; the next phone up resumes it")
	if err := p.d.StopBox(ctx, key, domain.MainBox); err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil {
		p.t.Fatal(err)
	}
	sh(p.t, "docker", "update", "--cpus", "2", p.box)
	p.run("for i in 1 2; do nohup sha256sum /dev/zero >/dev/null 2>&1 & done")
	defer func() {
		p.run("pkill -x sha256sum")
		sh(p.t, "docker", "update", "--cpus", strconv.Itoa(runtime.NumCPU()), p.box)
	}()
	p.up("from its saved state")
	p.kept("after a resume in a busy Box")
	p.run("docker kill moor-phone >/dev/null")
	p.up("cold start, its data kept: it stopped without phone down")
	p.kept("after a hard kill in a busy Box")
}

func (p phoneBox) windowsOverThePhone() {
	p.t.Helper()
	start := time.Now()
	p.underThePhone()
	p.paintedOver()
	p.t.Logf("the two windows over the phone took %.1f s", time.Since(start).Seconds())
}

// underThePhone puts a framed window over the running phone's place, where the phone's window stays above it.
func (p phoneBox) underThePhone() {
	p.t.Helper()
	_, w := p.phoneWindow()
	p.run(fmt.Sprintf("(DISPLAY=:0 xev -geometry %dx%d+%d+%d >/dev/null 2>&1 &); sleep 1", w.w, w.h, w.x, w.y))
	out, err := inBox(p.d, p.task, "phone up")
	p.run("pkill -x xev")
	if err != nil || out != "phone ready in 0 s: already running" {
		p.t.Errorf("phone up on a running phone with an ordinary window moved over its place said %q (%v), want it to say the phone is ready", out, err)
	}
	p.t.Logf("a running phone with an ordinary window over its place: %s", out)
}

func (p phoneBox) paintedOver() {
	p.t.Helper()
	_, w := p.phoneWindow()
	p.run(fmt.Sprintf(`(DISPLAY=:0 python3 -c 'import tkinter as t; r = t.Tk(); r.overrideredirect(True); r.geometry("%dx%d+%d+%d"); r.configure(bg="red"); r.mainloop()' >/dev/null 2>&1 &)
		timeout 10 sh -c 'until DISPLAY=:0 xwininfo -root -tree | grep -q "\"tk\""; do sleep 0.2; done'`, w.w, w.h, w.x, w.y))
	out, err := inBox(p.d, p.task, "phone up")
	p.run("pkill -f '[o]verrideredirect'")
	// Android draws nothing while its screen is idle, so the window keeps the covering window's picture until it changes.
	p.run("phone adb shell am start -W -a android.settings.SETTINGS >/dev/null; phone adb shell input keyevent HOME")
	if err == nil || !strings.Contains(out, "already running but not usable: ") || !strings.Contains(out, "left as it is") {
		p.t.Errorf("phone up on a running phone whose place an unmanaged window covers said %q (%v), want it to say the phone is not usable and leave it as it is", out, err)
	}
	p.t.Logf("a running phone whose place an unmanaged window covers: %s", out)
	start := time.Now()
	p.says("phone up", "phone ready in 0 s: already running")
	p.t.Logf("phone up on a running phone that draws took %.1f s", time.Since(start).Seconds())
}

// leftAsItIs hides the running phone's window from phone up, which finds the window by its name, so it reads black
// without harm to the phone. phone up must say why and leave the phone and the app on its screen as they are.
func (p phoneBox) leftAsItIs() {
	p.t.Helper()
	id, _ := p.phoneWindow()
	name := p.run("docker exec moor-phone xprop -id " + id + " WM_NAME | sed -n 's/^WM_NAME([A-Z_]*) = //p'")
	rename := func(to string) {
		p.run("docker exec moor-phone xprop -id " + id + " -set WM_NAME " + to)
		p.run("docker exec moor-phone xprop -id " + id + " -f _NET_WM_NAME 8u -set _NET_WM_NAME " + to)
	}
	p.run("phone adb shell am start -W -a android.settings.SETTINGS >/dev/null")
	rename("hidden")
	out, err := inBox(p.d, p.task, "phone up")
	rename(name)
	if err == nil || !strings.Contains(out, "already running") || !strings.Contains(out, "left as it is") {
		p.t.Fatalf("phone up on a running phone whose window reads black said %q (%v), want it to fail and leave the phone as it is", out, err)
	}
	p.t.Logf("a running phone whose window reads black: %s", out)
	p.says("docker inspect -f '{{.State.Running}}' moor-phone", "true")
	if focus := p.run("phone adb shell dumpsys window | grep mCurrentFocus"); !strings.Contains(focus, "com.android.settings") {
		p.t.Errorf("after phone up on a running phone whose window reads black the phone shows %s, want Settings still open", strings.TrimSpace(focus))
	}
	p.kept("after phone up on a running phone whose window reads black")
	p.says("phone up", "phone ready in 0 s: already running")
	p.run("phone adb shell input keyevent HOME")
}

// draws checks what a person watching sees: no app hangs, and the phone's window on the display is lit and changes
// when the phone's screen does.
func (p phoneBox) draws(when string) {
	p.t.Helper()
	if focus := p.run("phone adb shell dumpsys window | grep mCurrentFocus"); strings.Contains(focus, "Not Responding") {
		p.t.Errorf("after %s the phone shows %s", when, strings.TrimSpace(focus))
		p.whyHung()
	}
	home := p.grab()
	if !strings.ContainsFunc(home, func(r rune) bool { return r != '0' && r != ' ' && r != '\n' }) {
		p.t.Errorf("after %s the phone's window on the display is black", when)
	}
	p.run("phone adb shell am start -W -a android.settings.SETTINGS >/dev/null")
	defer p.run("phone adb shell input keyevent HOME")
	for deadline := time.Now().Add(10 * time.Second); p.grab() == home; time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			p.t.Errorf("after %s the phone's window on the display stayed the same for 10 s after Settings opened", when)
			return
		}
	}
}

// whyHung logs what a phone that shows "Not Responding" knows, while it is still running: CI keeps nothing else of it,
// and the next phone up starts a new emulator with an empty log. Android prints the reason and the CPU use of the
// seconds before it with the ANR, and the Box's cgroup says whether its 2 CPUs throttled the emulator.
func (p phoneBox) whyHung() {
	p.t.Helper()
	out, err := inBox(p.d, p.task, `
echo "== the ANR and the CPU use Android printed with it"
phone adb logcat -d -b main,system,events -v threadtime | grep -E -A40 'ANR in ' | head -n 90
echo "== what Android logged about the system UI process"
phone adb logcat -d -b main,system -v threadtime | grep -E 'SystemUI|systemui' | grep -vE 'Looper|idmap2d|dvm_lock' | grep -E ' [WE] |Skipped|dead|died|crash|ANR' | tail -n 20
echo "== boot progress"
phone adb logcat -d -b events -v threadtime | grep -E 'boot_progress|am_anr|am_proc_died' | cut -c1-150 | tail -n 25
echo "== the Box's CPU: threads, throttling, pressure"
nproc; cat /proc/loadavg /proc/pressure/cpu
grep -E 'nr_throttled|throttled_usec' /sys/fs/cgroup/cpu.stat
echo "== the emulator's own last lines"
docker logs --tail 25 moor-phone 2>&1 | grep -v process_memory_range
`)
	if err != nil {
		p.t.Logf("reading why the phone hung: %v", err)
	}
	p.t.Logf("what the phone knows of its hang:\n%s", out)
}

// grab is the phone's window on the display as 16x16 gray levels.
func (p phoneBox) grab() string {
	p.t.Helper()
	_, w := p.phoneWindow()
	return p.run(fmt.Sprintf("ffmpeg -loglevel error -f x11grab -video_size %dx%d -i :0+%d,%d -frames:v 1 -vf format=gray,scale=16:16 -f rawvideo - | od -An -v -tu1",
		w.w, w.h, w.x, w.y))
}

// keep installs an app of the system image again, so it lands in /data, and writes a file to the phone's storage.
func (p phoneBox) keep() {
	p.t.Helper()
	apk := p.run("phone adb shell pm path " + keptApp + " | sed -n 's/^package://p' | head -1")
	p.run("cd /workspace && phone adb pull " + apk + " /workspace/kept.apk >/dev/null && phone install /workspace/kept.apk")
	p.run("phone adb shell 'echo kept >/sdcard/Download/kept.txt && sync'")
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

func (p phoneBox) phoneWindow() (id string, phone window) {
	p.t.Helper()
	for l := range strings.Lines(p.run("docker exec moor-phone xwininfo -root -tree")) {
		if m := windowLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil && strings.Contains(l, `"Android Emulator - moor:`) {
			id, phone = strings.Fields(l)[0], window{atoi(m[1]), atoi(m[2]), atoi(m[3]), atoi(m[4])}
		}
	}
	return id, phone
}

// layout says what is wrong with the display, or "" when the browser is left and the phone right, both whole.
func (p phoneBox) layout() string {
	p.t.Helper()
	_, phone := p.phoneWindow()
	browser := p.browserWidth()
	if phone.w == 0 || browser > phone.x || phone.x+phone.w > 1920 || phone.y+phone.h > 1080 || browser < 1200 {
		return fmt.Sprintf("the browser is %d wide and the phone's window %+v, want the browser left and the phone right, both whole on 1920x1080", browser, phone)
	}
	return ""
}

// besideTheBrowser checks the layout once the phone is up, then saves a picture of the display where
// MOOR_TEST_SHOT_DIR names a folder.
func (p phoneBox) besideTheBrowser() {
	p.t.Helper()
	if bad := p.layout(); bad != "" {
		p.t.Error(bad)
	}
	if dir := os.Getenv("MOOR_TEST_SHOT_DIR"); dir != "" {
		p.run("ffmpeg -loglevel error -y -f x11grab -video_size 1920x1080 -i :0 -frames:v 1 /tmp/phone.png")
		shot := filepath.Join(dir, "box-phone.png")
		sh(p.t, "docker", "cp", p.box+":/tmp/phone.png", shot)
		p.t.Logf("the display with the phone: %s", shot)
	}
}

// takesBackTheRightEdge sets the strut the phone's window gave on a slow GitHub runner, where it was seen first at
// x 389 before the emulator moved it right: openbox caps it at half the display, so the browser shrinks to 960.
func (p phoneBox) takesBackTheRightEdge() {
	p.t.Helper()
	id, _ := p.phoneWindow()
	p.run("docker exec moor-phone xprop -id " + id + " -f _NET_WM_STRUT 32c -set _NET_WM_STRUT 0,1532,0,0")
	deadline := time.Now().Add(10 * time.Second)
	for {
		bad := p.layout()
		if bad == "" {
			return
		}
		if time.Now().After(deadline) {
			p.t.Errorf("10 s after the phone's window gave a strut from where it was first seen, %s", bad)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
