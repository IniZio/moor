package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// clickPage is a button over the whole page that counts its clicks, so a click anywhere in a full-screen window lands.
const clickPage = "data:text/html,<body style=margin:0><button id=b style=position:fixed;inset:0;width:100%;height:100% " +
	"onclick=this.textContent=++n>0</button><script>var n=0</script>"

// TestBoxDisplay starts a Box and watches its screen the way a viewer does: x11vnc -inetd through the adapter's exec.
func TestBoxDisplay(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "disp", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	box := d.name(key.Task, string(Box))
	waitForIcons(t, box)
	logIdle(t, box)
	b := displayBox{d: d, key: key, box: box}

	t.Run("the agent's shell finds the display", b.shellFindsTheDisplay)
	t.Run("the display shows a desktop with its panel and no dialog", b.desktopShows)
	t.Run("a double-click on the desktop's Terminal icon opens a terminal", b.iconOpensTerminal)
	t.Run("the terminal an icon opened exits and leaves the one idesk running", b.oneIdeskAfterIconLaunch)
	t.Run("a click on the panel's Terminal launcher opens a terminal", b.launcherOpensTerminal)
	t.Run("a viewer reads the whole display", b.viewerReadsTheWholeDisplay)
	t.Run("the agent's browser fills the display, a steering viewer clicks it and a watching one does not", b.browserOnTheDisplay)
	t.Run("the agent's browser opens maximised above the panel", b.browserAboveThePanel)
	t.Run("the screen helper shoots and clicks the display, and refuses while a person steers it", b.screenHelper)
	t.Run("an ended viewer leaves no process behind", b.endedViewerLeavesNothing)
	t.Run("a Box put to sleep and woken keeps a desktop that answers", b.desktopWakes)
	t.Run("a Box started on a stale display lock gets its display", b.staleLockDisplay)
}

func (b displayBox) shellFindsTheDisplay(t *testing.T) {
	d, key := b.d, b.key
	if out, err := inBox(d, key.Task, "echo \"$DISPLAY $AGENT_BROWSER_NO_XVFB\""); err != nil || out != ":0 1" {
		t.Errorf("DISPLAY and AGENT_BROWSER_NO_XVFB in the agent's shell: %v: %q, want \":0 1\"", err, out)
	}
}

func (b displayBox) desktopShows(t *testing.T) {
	win, root := desktopWindows(t, b.box), rootWindows(t, b.box)
	if mean := meanGray(grab(t, b.box, "1920x1080", 0, 0)); mean < 16 {
		t.Errorf("the display's mean grey is %d of 255: the desktop is black", mean)
	}
	if !slices.ContainsFunc(win, isPanel) {
		t.Errorf("the display's windows are %q, want the panel's dock", win)
	}
	if missing := missingIcons(root); len(missing) > 0 {
		t.Errorf("no 48x48 window shows the desktop icons %q; the root's windows are %q", missing, root)
	}
	if i := slices.IndexFunc(win, func(w string) bool { return strings.Contains(w, "_NET_WM_WINDOW_TYPE_DIALOG") }); i >= 0 {
		t.Errorf("a dialog is up at start: %q", win[i])
	}
}

// The panel's second launcher, Terminal, sits here as the panel's settings place it at the display's bottom left.
const terminalX, terminalY = 55, 1060

// The viewer stays open until the terminal shows: x11vnc holds the click in its X buffer a while after it answers the
// update settle asks for, and a Close that kills it then drops the click.
func (b displayBox) launcherOpensTerminal(t *testing.T) {
	v := view(t, b.d, b.key.Task, true)
	v.click(terminalX, terminalY)
	defer b.closeTerminal(t)
	b.waitTerminal(t)
	_ = v.Close()
}

// desktopIcons are idesk's icons in the build's order: 48 px square at x 36, one every 104 px down from y 10.
var desktopIcons = []string{"workspace", "Browser", "Files", "Image Viewer", "Terminal", "Text Editor"}

func iconAt(i int) (x, y int) { return 36, 10 + 104*i }

func missingIcons(root []string) []string {
	var missing []string
	for i, name := range desktopIcons {
		if x, y := iconAt(i); !slices.Contains(root, fmt.Sprintf("48x48+%d+%d", x, y)) {
			missing = append(missing, name)
		}
	}
	return missing
}

func (b displayBox) iconOpensTerminal(t *testing.T) {
	if win := desktopWindows(t, b.box); slices.ContainsFunc(win, isTerminal) {
		t.Fatalf("a terminal is up before the double-click: %q", win)
	}
	x, y := iconAt(slices.Index(desktopIcons, "Terminal"))
	v := view(t, b.d, b.key.Task, true)
	v.doubleClick(uint16(x+24), uint16(y+24))
	defer b.closeTerminal(t)
	b.waitTerminal(t)
	_ = v.Close()
}

func (b displayBox) oneIdeskAfterIconLaunch(t *testing.T) {
	time.Sleep(2 * time.Second)
	out := sh(t, "docker", "exec", b.box, "sh", "-c", `echo "$(pgrep -cx idesk) $(grep -c 'idesk exited' /run/user/$(id -u)/desktop.log)"`)
	if out != "1 0" {
		t.Errorf("idesk processes and 'idesk exited' log lines are %q, want \"1 0\":\n%s", out, b.desktopState())
	}
}

func (b displayBox) closeTerminal(t *testing.T) {
	_, _ = exec.Command("docker", "exec", b.box, "pkill", "-x", "lxterminal").CombinedOutput()
	for range 40 {
		if !slices.ContainsFunc(desktopWindows(t, b.box), isTerminal) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Errorf("10 s after pkill lxterminal a terminal is still on the display")
}

func (b displayBox) waitTerminal(t *testing.T) {
	t.Helper()
	var win []string
	for range 60 {
		if win = desktopWindows(t, b.box); slices.ContainsFunc(win, isTerminal) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Logf("the desktop's programs and the log's end:\n%s", b.desktopState())
	t.Errorf("15 s after the click the windows are %q, want a terminal", win)
}

// desktopState lists the desktop's programs with seconds run and resident KiB, then the last 30 lines of its log: whether the terminal started.
func (b displayBox) desktopState() string {
	out, err := exec.Command("docker", "exec", b.box, "sh", "-c", `ps -eo pid,etimes,rss,args | grep -E '[l]xterminal|[t]int2|[o]penbox|[X]vfb|[i]desk|[b]ox-desktop'; tail -n 30 /run/user/$(id -u)/desktop.log`).CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s(%v)", out, err)
	}
	return string(out)
}

func (b displayBox) browserAboveThePanel(t *testing.T) {
	if out, err := inBox(b.d, b.key.Task, "agent-browser open 'data:text/html,above' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(b.d, b.key.Task, "agent-browser close") }()
	got, err := inBox(b.d, b.key.Task, "agent-browser eval '[screenX, screenY, outerWidth, outerHeight].join()'")
	if got = strings.Trim(got, `"`); err != nil || got != "0,0,1920,1040" {
		t.Errorf("the browser's x, y, width and height are %q (%v), want 0,0,1920,1040: the whole display above the 40 px panel", got, err)
	}
}

func (b displayBox) desktopWakes(t *testing.T) {
	ctx := context.Background()
	clock := func() []byte { return grab(t, b.box, "80x40", 1840, 1040) }
	before := clock()
	if _, err := b.d.SleepBox(ctx, b.key, domain.MainBox); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	if woke, err := b.d.StartBox(ctx, b.key, domain.MainBox, nil, nil); err != nil || woke != domain.BoxWokeFromSleep {
		t.Fatalf("wake: %v, %v", woke, err)
	}
	moved := false
	for range 75 {
		if moved = !slices.Equal(clock(), before); moved {
			break
		}
		time.Sleep(time.Second)
	}
	if !moved {
		t.Errorf("75 s after the wake the panel's clock shows what it showed before the sleep")
	}
	b.launcherOpensTerminal(t)
}

// desktopWindows lists each window the window manager manages as its WM_CLASS and _NET_WM_WINDOW_TYPE.
func desktopWindows(t *testing.T, box string) []string {
	t.Helper()
	out := sh(t, "docker", "exec", "-e", "DISPLAY=:0", box, "sh", "-c",
		`for w in $(xprop -root _NET_CLIENT_LIST | sed 's/.*# //; s/,//g'); do xprop -id $w WM_CLASS _NET_WM_WINDOW_TYPE | tr '\n' ' '; echo; done`)
	return strings.Split(out, "\n")
}

// rootWindows lists every window under the root as WxH+X+Y on the display, as xwininfo prints it, override-redirect ones too.
func rootWindows(t *testing.T, box string) []string {
	t.Helper()
	out := sh(t, "docker", "exec", "-e", "DISPLAY=:0", box, "xwininfo", "-root", "-tree")
	var geo []string
	for l := range strings.Lines(out) {
		if f := strings.Fields(l); len(f) >= 2 && strings.HasPrefix(f[len(f)-1], "+") {
			w, _, _ := strings.Cut(f[len(f)-2], "+")
			geo = append(geo, w+f[len(f)-1])
		}
	}
	return geo
}

func isPanel(w string) bool    { return strings.Contains(w, "_NET_WM_WINDOW_TYPE_DOCK") }
func isTerminal(w string) bool { return strings.Contains(strings.ToLower(w), "lxterminal") }

// grab is a part of the display, size at x, y, in grey, one byte a pixel.
func grab(t *testing.T, box, size string, x, y int) []byte {
	t.Helper()
	out, err := exec.Command("docker", "exec", box, "ffmpeg", "-loglevel", "error", "-f", "x11grab", "-video_size", size,
		"-i", fmt.Sprintf(":0+%d,%d", x, y), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "gray", "-").Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("grab %s at %d,%d: %v", size, x, y, err)
	}
	return out
}

func meanGray(px []byte) int {
	sum := 0
	for _, p := range px {
		sum += int(p)
	}
	return sum / len(px)
}

func (b displayBox) viewerReadsTheWholeDisplay(t *testing.T) {
	d, key, box := b.d, b.key, b.box
	v := view(t, d, key.Task, false)
	if v.w != 1920 || v.h != 1080 {
		t.Errorf("the display is %dx%d, want 1920x1080", v.w, v.h)
	}
	t.Logf("with a viewer open:\n%s", sh(t, "docker", "exec", box, "ps", "-o", "rss=,comm=", "-C", "Xvfb,openbox,x11vnc,socat"))
}

func (b displayBox) browserOnTheDisplay(t *testing.T) {
	d, key, box := b.d, b.key, b.box
	if out, err := inBox(d, key.Task, "agent-browser open '"+clickPage+"' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	if n := sh(t, "docker", "exec", box, "sh", "-c", "pgrep -c Xvfb || :"); n != "1" {
		t.Errorf("%s Xvfb processes run, want the Box's one: agent-browser started a display no viewer sees", n)
	}
	steer := func() {
		v := view(t, d, key.Task, true)
		v.click(1800, 1000)
		_ = v.Close()
		b.noViewerLeft(t)
	}
	steer()
	clicked(t, d, key.Task, "1")
	v := view(t, d, key.Task, false)
	v.click(1800, 1000)
	_ = v.Close()
	steer()
	clicked(t, d, key.Task, "2")
}

func (b displayBox) screenHelper(t *testing.T) {
	d, key := b.d, b.key
	_ = exec.Command("docker", "exec", b.box, "pkill", "-KILL", "-x", "x11vnc").Run()
	if out, err := inBox(d, key.Task, "agent-browser open '"+clickPage+"' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	if out, err := inBox(d, key.Task, "f=$(screen shot) && ffprobe -v error -show_entries stream=width,height -of csv=p=0 \"$f\""); err != nil || out != "1280,720" {
		t.Errorf("screen shot: %v: %q, want the display scaled to 1280,720", err, out)
	}
	if out, err := inBox(d, key.Task, "screen click 900 500"); err != nil {
		t.Fatalf("screen click: %v: %s", err, out)
	}
	clicked(t, d, key.Task, "1")
	v := view(t, d, key.Task, true)
	out, err := inBox(d, key.Task, "screen click 900 500")
	_ = v.Close()
	if err == nil || !strings.Contains(out, "a person holds the screen") {
		t.Errorf("screen click while a person steers: %v: %q, want a refusal", err, out)
	}
	clicked(t, d, key.Task, "1")
}

func (b displayBox) endedViewerLeavesNothing(t *testing.T) {
	_ = view(t, b.d, b.key.Task, false).Close()
	t.Logf("PID 1 is %s", sh(t, "docker", "exec", b.box, "ps", "-o", "comm=", "-p", "1"))
	b.noViewerLeft(t)
}

// noViewerLeft waits up to 10 s for the Box's viewer processes and dead entries to go, and fails naming those left.
func (b displayBox) noViewerLeft(t *testing.T) {
	t.Helper()
	var left []string
	for range 40 {
		if left = viewerLeftovers(t, b.box); len(left) == 0 {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Errorf("after the viewer ended these are left (Z is a dead entry no one reaped): %q", left)
}

func (b displayBox) staleLockDisplay(t *testing.T) {
	d, key, box := b.d, b.key, b.box
	sh(t, "docker", "exec", box, "sh", "-c", "pkill -x Xvfb; while [ -e /tmp/.X0-lock ]; do sleep 0.1; done; "+
		"mkdir -p /tmp/.X11-unix && printf '%10d\\n' 1 >/tmp/.X0-lock && : >/tmp/.X11-unix/X0")
	if err := d.StopBox(context.Background(), key, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	if started, err := d.StartBox(context.Background(), key, domain.MainBox, nil, nil); err != nil || started != domain.BoxStartedFromStop {
		t.Fatalf("start the stopped Box: %v, %v", started, err)
	}
	if v := view(t, d, key.Task, false); v.w != 1920 {
		t.Errorf("the restarted Box's display is %d wide, want 1920", v.w)
	}
}

// viewerLeftovers are the Box's dead entries and a viewer's processes still running, as ps lists them.
func viewerLeftovers(t *testing.T, box string) []string {
	var left []string
	for l := range strings.Lines(sh(t, "docker", "exec", box, "ps", "-eo", "pid=,stat=,comm=")) {
		if f := strings.Fields(l); len(f) == 3 && (strings.HasPrefix(f[1], "Z") || f[2] == "x11vnc" || f[2] == "socat") {
			left = append(left, strings.TrimSpace(l))
		}
	}
	return left
}

// displayBox is the started Box each case of TestBoxDisplay reads.
type displayBox struct {
	d   *Docker
	key Key
	box string
}

// logIdle reads the Box's memory at rest three times, three seconds apart, and the Box image's size.
func logIdle(t *testing.T, box string) {
	var reads []string
	for i := range 3 {
		if i > 0 {
			time.Sleep(3 * time.Second)
		}
		reads = append(reads, sh(t, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", box))
	}
	t.Logf("idle memory %q, image %s bytes", reads, sh(t, "docker", "image", "inspect", "-f", "{{.Size}}", testImages.Box))
}

// clicked waits for the page's count to reach want, and fails if it reads anything else, naming the viewers left
// on the display and the desktop's programs.
func clicked(t *testing.T, d *Docker, task domain.TaskID, want string) {
	t.Helper()
	var out string
	for range 40 {
		var err error
		if out, err = inBox(d, task, "agent-browser get text '#b'"); err == nil && out >= want {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if out != want {
		b := displayBox{d: d, box: d.name(task, string(Box))}
		t.Logf("viewer processes left: %q\nthe desktop's programs and the log's end:\n%s", viewerLeftovers(t, b.box), b.desktopState())
		t.Fatalf("the page counted %q clicks, want %s", out, want)
	}
}

// viewer is an RFB 3.8 client on one x11vnc -inetd through the adapter's Screen, as a person's browser speaks to it.
type viewer struct {
	io.ReadWriteCloser
	t    *testing.T
	r    *bufio.Reader
	w, h int
	bpp  int
}

// view opens a viewer that steers or only watches; its Close ends its x11vnc in the Box, as the Screen op does.
func view(t *testing.T, d *Docker, task domain.TaskID, steer bool) *viewer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	rw, err := d.Screen(ctx, task, domain.MainBox, steer)
	if err != nil {
		t.Fatal(err)
	}
	return handshake(t, rw)
}

// handshake speaks RFB 3.8 up to the server's init on rw, a viewer's stream to one x11vnc.
func handshake(t *testing.T, rw io.ReadWriteCloser) *viewer {
	t.Helper()
	v := &viewer{ReadWriteCloser: rw, t: t, r: bufio.NewReader(rw)}
	t.Cleanup(func() { _ = v.Close() })
	if first, err := v.r.ReadString('\n'); !strings.HasPrefix(first, "RFB 003.008") {
		t.Fatalf("a viewer read %q (%v), want a line starting RFB 003.008", first, err)
	}
	v.send([]byte("RFB 003.008\n"))
	types := v.read(int(v.byte()))
	if !slices.Contains(types, 1) {
		t.Fatalf("security types %v, want None (1) for -nopw", types)
	}
	v.send([]byte{1})
	if res := v.u32(); res != 0 {
		t.Fatalf("security result %d, want 0", res)
	}
	v.send([]byte{1})
	v.w, v.h = int(v.u16()), int(v.u16())
	v.bpp = int(v.read(16)[0])
	v.read(int(v.u32()))
	return v
}

// doubleClick presses and releases the left button twice at x, y, as fast as a person's double-click.
func (v *viewer) doubleClick(x, y uint16) {
	for _, mask := range []byte{0, 1} {
		v.send(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{5, mask}, x), y))
	}
	v.click(x, y)
}

// click presses and releases the left button at x, y, then waits for a screen update, which x11vnc sends only after it
// has handled every message before the request.
func (v *viewer) click(x, y uint16) {
	for _, mask := range []byte{0, 1, 0} {
		v.send(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{5, mask}, x), y))
	}
	v.settle()
}

func (v *viewer) settle() {
	v.send([]byte{3, 0, 0, 0, 0, 0, 0, 1, 0, 1})
	for {
		switch kind := v.byte(); kind {
		case 0:
			v.skipUpdate()
			return
		case 2:
		case 3:
			v.read(3)
			v.read(int(v.u32()))
		default:
			v.t.Fatalf("server message type %d, want an update, a bell or cut text", kind)
		}
	}
}

// skipUpdate reads past the rest of a screen update in raw encoding.
func (v *viewer) skipUpdate() {
	v.byte()
	for range v.u16() {
		v.u16()
		v.u16()
		w, h := int(v.u16()), int(v.u16())
		if enc := v.u32(); enc != 0 {
			v.t.Fatalf("a rectangle in encoding %d, want raw, the only one this viewer asks for", enc)
		}
		v.read(w * h * v.bpp / 8)
	}
}

func (v *viewer) send(b []byte) {
	if _, err := v.Write(b); err != nil {
		v.t.Fatalf("write to the viewer: %v", err)
	}
}

func (v *viewer) read(n int) []byte {
	b := make([]byte, n)
	if _, err := io.ReadFull(v.r, b); err != nil {
		v.t.Fatalf("read from the viewer: %v", err)
	}
	return b
}

func (v *viewer) byte() byte  { return v.read(1)[0] }
func (v *viewer) u16() uint16 { return binary.BigEndian.Uint16(v.read(2)) }
func (v *viewer) u32() uint32 { return binary.BigEndian.Uint32(v.read(4)) }
