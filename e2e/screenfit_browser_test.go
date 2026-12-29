//go:build browser

package e2e

import (
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Each browser call and the cleanup carry a timeout, so a hung Chrome fails the test instead of holding it.
func screenBrowser(t *testing.T, page string, w, h string) func(args ...string) string {
	t.Helper()
	session := "fit-" + randHex(t, 4)
	run := func(limit time.Duration, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		out, err := exec.CommandContext(ctx, "agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	t.Cleanup(func() { _, _ = run(20*time.Second, "close") })
	ab := func(args ...string) string {
		t.Helper()
		out, err := run(60*time.Second, args...)
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return out
	}
	ab("set", "viewport", w, h)
	ab("open", page)
	return ab
}

type screenBox struct {
	W, H, Top, Bottom, Left float64
	WellW, WellBottom       float64
}

func measureScreen(t *testing.T, ab func(...string) string) screenBox {
	t.Helper()
	var b screenBox
	js := "(() => { const f = document.querySelector('iframe.mo-screen-frame'); const w = document.getElementById('screenwell'); if (!f || !w) return ''; const r = f.getBoundingClientRect(), q = w.getBoundingClientRect(); return JSON.stringify({W: r.width, H: r.height, Top: r.top, Bottom: r.bottom, Left: r.left, WellW: q.width, WellBottom: q.bottom}); })()"
	if out := unquoted(t, ab("eval", js)); out != "" {
		if err := json.Unmarshal([]byte(out), &b); err != nil {
			t.Fatalf("measure %q: %v", out, err)
		}
	}
	return b
}

// The Screen tab of a Box with a 1920x1080 display is 16 by 9 and ends where the picture ends, so no black band sits
// above or below it, on a wide window and on a phone's.
func TestTheScreenTabTakesTheShapeOfTheDisplayItShows(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	box := l.name("box")
	page := asPerson(t, l.pt.addr, "Mia") + "/tasks/" + string(l.id) + "/screen"
	for _, size := range [][2]string{{"1600", "1000"}, {"390", "844"}} {
		ab := screenBrowser(t, page, size[0], size[1])
		var got screenBox
		eventually(t, 30*time.Second, "the viewer's frame laid out at "+size[0], func() bool {
			got = measureScreen(t, ab)
			return got.W > 0 && got.H > 0
		})
		time.Sleep(time.Second)
		got = measureScreen(t, ab)
		if want := got.W * 9 / 16; math.Abs(got.H-want) > 3 {
			t.Errorf("at %sx%s the viewer is %.0fx%.0f, want its height within 3 px of %.0f (16 by 9): a band of %.0f px would show", size[0], size[1], got.W, got.H, want, math.Abs(got.H-want)/2)
		}
		if got.W < got.WellW-2 {
			t.Errorf("at %sx%s the viewer is %.0f wide in a pane %.0f wide", size[0], size[1], got.W, got.WellW)
		}
		if got.WellBottom-got.Bottom > 2 {
			t.Errorf("at %sx%s the pane runs %.0f px below the picture", size[0], size[1], got.WellBottom-got.Bottom)
		}
		eventually(t, 30*time.Second, "one viewer in the Box", func() bool { return len(viewersIn(t, box)) >= 1 })
	}
	l.cancel(t)
}
