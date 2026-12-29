package docker

import (
	"bufio"
	"context"
	"encoding/binary"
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
	logIdle(t, box)
	b := displayBox{d: d, key: key, box: box}

	t.Run("the agent's shell finds the display", b.shellFindsTheDisplay)
	t.Run("a viewer reads the whole display", b.viewerReadsTheWholeDisplay)
	t.Run("the agent's browser fills the display, a steering viewer clicks it and a watching one does not", b.browserOnTheDisplay)
	t.Run("an ended viewer leaves no process behind", b.endedViewerLeavesNothing)
	t.Run("a Box started on a stale display lock gets its display", b.staleLockDisplay)
}

func (b displayBox) shellFindsTheDisplay(t *testing.T) {
	d, key := b.d, b.key
	if out, err := inBox(d, key.Task, "echo \"$DISPLAY $AGENT_BROWSER_NO_XVFB\""); err != nil || out != ":0 1" {
		t.Errorf("DISPLAY and AGENT_BROWSER_NO_XVFB in the agent's shell: %v: %q, want \":0 1\"", err, out)
	}
}

func (b displayBox) viewerReadsTheWholeDisplay(t *testing.T) {
	d, key, box := b.d, b.key, b.box
	v := view(t, d, key.Task)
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
	steer := func() { v := view(t, d, key.Task); v.click(1800, 1000); _ = v.Close() }
	steer()
	clicked(t, d, key.Task, "1")
	v := view(t, d, key.Task, "-viewonly")
	v.click(1800, 1000)
	_ = v.Close()
	steer()
	clicked(t, d, key.Task, "2")
}

func (b displayBox) endedViewerLeavesNothing(t *testing.T) {
	d, key, box := b.d, b.key, b.box
	_ = view(t, d, key.Task).Close()
	// The op ends a viewer's x11vnc itself, since it outlives its closed exec.
	if out, err := exec.Command("docker", "exec", box, "pkill", "-KILL", "-x", "x11vnc").CombinedOutput(); err != nil {
		t.Logf("pkill x11vnc: %v: %s", err, out)
	}
	t.Logf("PID 1 is %s", sh(t, "docker", "exec", box, "ps", "-o", "comm=", "-p", "1"))
	var left []string
	for range 40 {
		if left = viewerLeftovers(t, box); len(left) == 0 {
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
	if v := view(t, d, key.Task); v.w != 1920 {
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

// clicked waits for the page's count to reach want, and fails if it reads anything else.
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
		t.Fatalf("the page counted %q clicks, want %s", out, want)
	}
}

// viewer is an RFB 3.8 client on one x11vnc -inetd, as a person's browser speaks to it.
type viewer struct {
	io.ReadWriteCloser
	t    *testing.T
	r    *bufio.Reader
	w, h int
	bpp  int
}

func view(t *testing.T, d *Docker, task domain.TaskID, flags ...string) *viewer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	vnc := strings.Join(append([]string{"x11vnc -inetd -display \\:0 -nopw -q"}, flags...), " ")
	rw, err := d.Exec(ctx, task, Box, "socat", "STDIO", "EXEC:"+vnc)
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

// click presses and releases the left button at x, y, then waits for a screen update, which x11vnc sends only after it
// has handled every message before the request.
func (v *viewer) click(x, y uint16) {
	for _, mask := range []byte{0, 1, 0} {
		v.send(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{5, mask}, x), y))
	}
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
