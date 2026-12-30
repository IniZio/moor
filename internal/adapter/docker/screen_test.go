package docker

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// TestBoxScreen watches and steers a Box's display through Docker.Screen, the runner's Host.Screen, and checks that a
// viewer that ends, by close or by its context, leaves none of its processes in the Box while another viewer goes on.
func TestBoxScreen(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "scrn", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	b := screenBox{d: d, key: key, box: d.name(key.Task, string(Box))}
	if out, err := inBox(d, key.Task, "agent-browser open '"+clickPage+"' >/dev/null"); err != nil {
		t.Fatalf("agent-browser open: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, key.Task, "agent-browser close") }()
	browserFills(t, d, key.Task)

	watcher, steerer := b.open(t, context.Background(), false), b.open(t, context.Background(), true)
	if watcher.w != 1920 || steerer.h != 1080 {
		t.Errorf("the screens are %dx%d and %dx%d, want 1920x1080", watcher.w, watcher.h, steerer.w, steerer.h)
	}
	watcher.click(1800, 1000)
	steerer.click(1800, 1000)
	clicked(t, d, key.Task, "1")
	logScreenCost(t, b.box, steerer)

	_ = steerer.Close()
	viewersLeft(t, b.box, 1)
	watcher.click(10, 10)

	ctx, cancel := context.WithCancel(context.Background())
	_ = b.open(t, ctx, true)
	viewersLeft(t, b.box, 2)
	cancel()
	viewersLeft(t, b.box, 1)
	watcher.click(10, 10)

	_ = watcher.Close()
	viewersLeft(t, b.box, 0)
	b.noDisplay(t)
}

type screenBox struct {
	d   *Docker
	key Key
	box string
}

func (b screenBox) open(t *testing.T, ctx context.Context, steer bool) *viewer {
	t.Helper()
	rw, err := b.d.Screen(ctx, b.key.Task, domain.MainBox, steer)
	if err != nil {
		t.Fatalf("open the screen: %v", err)
	}
	t.Cleanup(func() { _ = rw.Close() })
	return handshake(t, rw)
}

func (b screenBox) noDisplay(t *testing.T) {
	sh(t, "docker", "exec", b.box, "sh", "-c", "pkill -x Xvfb; while [ -e /tmp/.X0-lock ]; do sleep 0.1; done")
	_, err := b.d.Screen(context.Background(), b.key.Task, domain.MainBox, false)
	if !errors.Is(err, ErrNoScreen) || !strings.HasSuffix(err.Error(), ": XOpenDisplay failed (:0)") {
		t.Errorf("a screen with no display answered %v, want ErrNoScreen with x11vnc's own first line", err)
	}
	t.Logf("with no display: %v", err)
	viewersLeft(t, b.box, 0)
}

// viewersLeft waits for want viewers' x11vnc and socat each and no unreaped entry in the Box, failing naming the rest.
func viewersLeft(t *testing.T, box string, want int) {
	t.Helper()
	var left []string
	for range 40 {
		left = viewerLeftovers(t, box)
		vnc, socat, dead := 0, 0, 0
		for _, l := range left {
			switch f := strings.Fields(l); {
			case strings.HasPrefix(f[1], "Z"):
				dead++
			case f[2] == "x11vnc":
				vnc++
			case f[2] == "socat":
				socat++
			}
		}
		if vnc == want && socat == want && dead == 0 {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("want %d viewers in the Box, these run: %q", want, left)
}

// logScreenCost reads each x11vnc's resident memory three times and times three full screen updates in raw encoding.
func logScreenCost(t *testing.T, box string, v *viewer) {
	var mem, rates []string
	for range 3 {
		mem = append(mem, strings.Join(strings.Fields(sh(t, "docker", "exec", box, "ps", "-o", "rss=", "-C", "x11vnc")), "+")+" KiB")
		start := time.Now()
		v.send([]byte{3, 0, 0, 0, 0, 0, 0x07, 0x80, 0x04, 0x38})
		for v.byte() != 0 {
		}
		v.skipUpdate()
		bytes := float64(v.w * v.h * v.bpp / 8)
		rates = append(rates, strconv.FormatFloat(bytes/time.Since(start).Seconds()/(1<<20), 'f', 1, 64)+" MiB/s")
	}
	t.Logf("x11vnc resident %q; a full raw update at %q", mem, rates)
}
