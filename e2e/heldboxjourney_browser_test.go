//go:build browser

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// heldPage is one browser page of Mia's held Box api: ab drives it and the helpers read what it shows.
type heldPage struct {
	session, shots string
}

func openHeldPage(t *testing.T, portal, path, shots string) heldPage {
	t.Helper()
	session := "heldbox-" + randHex(t, 4)
	t.Cleanup(func() { _, _ = runCmd("timeout", "20", "agent-browser", "--session", session, "close") })
	p := heldPage{session: session, shots: shots}
	p.ab(t, "set", "viewport", "1600", "1000")
	p.ab(t, "open", portal+path)
	return p
}

// ab runs one agent-browser command on the page and fails t, the calling test or subtest, when it fails.
func (p heldPage) ab(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("timeout", append([]string{"60", "agent-browser", "--session", p.session}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("agent-browser %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (p heldPage) text(t *testing.T, js string) string {
	t.Helper()
	return strings.ReplaceAll(evalString(t, func(args ...string) string { return p.ab(t, args...) }, js), "\u00a0", " ")
}

func (p heldPage) section(t *testing.T, label string) string {
	return p.text(t, `document.querySelector('[aria-label="`+label+`"]')?.innerText ?? ""`)
}

// shell is the Shell tab's terminal with its wrapped rows joined, so a long line reads as one.
func (p heldPage) shell(t *testing.T) string {
	return strings.ReplaceAll(p.text(t, `document.querySelector("#boxterm-main .xterm-rows")?.innerText ?? ""`), "\n", "")
}

func (p heldPage) run(t *testing.T, line string) {
	t.Helper()
	p.ab(t, "click", "#boxterm-main")
	p.ab(t, "keyboard", "type", line)
	p.ab(t, "press", "Enter")
}

func (p heldPage) strip(t *testing.T) string {
	return p.text(t, `(document.getElementById("screensays")?.textContent ?? "") + " | " + (document.getElementById("screenhand")?.checkVisibility() ? document.getElementById("screenhand").textContent : "")`)
}

// saw waits d for ok, and on a miss saves a screenshot named shot and marks t failed with what the page read.
func (p heldPage) saw(t *testing.T, d time.Duration, shot, what string, ok func() bool, read func() string) bool {
	t.Helper()
	if waitFor(d, ok) {
		return true
	}
	p.ab(t, "screenshot", filepath.Join(p.shots, shot))
	t.Errorf("timed out after %s waiting for %s; the page reads:\n%s", d, what, read())
	return false
}

// within is saw that stops t on a miss.
func (p heldPage) within(t *testing.T, d time.Duration, shot, what string, ok func() bool, read func() string) {
	t.Helper()
	if !p.saw(t, d, shot, what, ok, read) {
		t.FailNow()
	}
}

// A person makes a Box of their own with no task in it and uses its page: who is here, its tasks and what it may
// reach; its Screen; its Shell, where a refused host says so and Allow on the page lets it through; Take over and
// Hand back, which a second page of the same Box follows; and ssh, which Here now lists while it is open.
func TestAPersonWalksThroughTheirHeldBoxPage(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	api := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(api+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("make Box api: %s", resp.Status)
	}
	waitHeldBox(t, l, "Mia", "api", func() bool { return heldSSHName(t, api, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	up := upstream(t, t.TempDir(), l.prefix, b.Key)
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	must(t, os.MkdirAll(shots, 0o755))
	portal := asPerson(t, l.pt.addr, "Mia")
	a := openHeldPage(t, portal, "/boxes/api", shots)

	t.Run("the page shows who is here, its tasks, what it may reach and its screen", func(t *testing.T) { heldPageShown(t, a) })
	t.Run("the shell says a refused host is refused and Allow on the page lets it through", func(t *testing.T) { heldShellAllows(t, a) })
	t.Run("take over and hand back show on both pages of the Box", func(t *testing.T) {
		heldSeatFollows(t, a, openHeldPage(t, portal, "/boxes/api", shots))
	})
	t.Run("ssh into the Box shows under Here now while it is open", func(t *testing.T) { heldSSHHere(t, l, a) })

	mustRun(t, "docker", "rm", "-f", up)
	del, err := http.NewRequest(http.MethodDelete, api+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, api, "api") == "-" })
	l.cancel(t)
}

func heldPageShown(t *testing.T, a heldPage) {
	side := func() string { return a.text(t, `document.querySelector(".mo-box-side")?.innerText ?? ""`) }
	a.within(t, 30*time.Second, "heldbox-side.png", "Here now, Tasks and May reach", func() bool {
		s := side()
		return strings.Contains(s, "Here now") && strings.Contains(s, "No task has worked in this Box yet.") && strings.Contains(s, "May reach")
	}, side)
	var drawn float64
	a.within(t, time.Minute, "heldbox-screen.png", "the screen's frames", func() bool { drawn = a.drawn(t); return drawn > 0.3 },
		func() string {
			return fmt.Sprintf("%.0f%% of the screen's frame is drawn; strip: %s", 100*drawn, a.strip(t))
		})
	a.ab(t, "screenshot", filepath.Join(a.shots, "heldbox-page.png"))
}

// drawn is the share of the Screen's frame, in a screenshot, that is not the viewer's empty background #171411: the
// viewer's frame is sandboxed with no origin, so the page cannot read it, and what it draws is what a person sees.
func (p heldPage) drawn(t *testing.T) float64 {
	t.Helper()
	var r struct{ X, Y, W, H, Inner float64 }
	must(t, json.Unmarshal([]byte(evalString(t, func(args ...string) string { return p.ab(t, args...) },
		`(() => { const f = document.querySelector("iframe.mo-screen-frame"); if (!f) return "{}"; const r = f.getBoundingClientRect(); return JSON.stringify({X: r.x, Y: r.y, W: r.width, H: r.height, Inner: innerWidth}); })()`)), &r))
	if r.W == 0 {
		return 0
	}
	shot := filepath.Join(t.TempDir(), "screen.png")
	p.ab(t, "screenshot", shot)
	f, err := os.Open(shot)
	must(t, err)
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	must(t, err)
	k := float64(img.Bounds().Dx()) / r.Inner
	var all, drawn int
	for y := int(r.Y * k); y < int((r.Y+r.H)*k); y += 4 {
		for x := int(r.X * k); x < int((r.X+r.W)*k); x += 4 {
			c, _ := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			all++
			if c != (color.RGBA{0x17, 0x14, 0x11, 0xff}) {
				drawn++
			}
		}
	}
	return float64(drawn) / float64(max(all, 1))
}

func heldShellAllows(t *testing.T, a heldPage) {
	a.ab(t, "open", strings.TrimSuffix(a.ab(t, "get", "url"), "/shell")+"/shell")
	shellLive := func() bool { return a.text(t, `document.getElementById("boxsays")?.textContent ?? ""`) == live }
	a.within(t, 30*time.Second, "heldbox-shell.png", "the shell connected", shellLive, func() string { return a.section(t, "Box shell") })
	a.run(t, "curl -s http://later-api.test/x; echo curl-exit=$?")
	a.within(t, 30*time.Second, "heldbox-refused-shell.png", "moor's refusal in the shell", func() bool {
		s := a.shell(t)
		return strings.Contains(s, "curl-exit=") && strings.Contains(s, "moor refused GET http://later-api.test/x") &&
			strings.Contains(s, "moor box blocked api") && strings.Contains(s, "/boxes/api (Refused requests)")
	}, func() string { return a.shell(t) })

	listed := func() bool { return strings.Contains(a.section(t, "Refused requests"), "later-api.test") }
	if !waitFor(10*time.Second, listed) {
		t.Log("Refused requests did not list later-api.test live; reloading the page")
		a.ab(t, "reload")
	}
	a.within(t, 30*time.Second, "heldbox-refused-list.png", "later-api.test under Refused requests", listed, func() string { return a.section(t, "Refused requests") })
	a.ab(t, "eval", `[...document.querySelectorAll('[aria-label="Refused requests"] .mo-dl-host')].find((h) => h.innerText.includes("later-api.test")).querySelector("button[data-variant=default]").click(), 0`)
	a.within(t, 30*time.Second, "heldbox-allowed.png", "later-api.test gone from Refused requests", func() bool { return !listed() }, func() string { return a.section(t, "Refused requests") })

	a.ab(t, "click", `nav[aria-label="Screen and Shell"] a[href$="/shell"]`)
	a.within(t, 30*time.Second, "heldbox-shell-again.png", "the shell connected again", shellLive, func() string { return a.section(t, "Box shell") })
	a.run(t, `for i in $(seq 20); do c=$(curl -s -o /dev/null -w '%{http_code}' http://later-api.test/x); [ "$c" = 200 ] && break; sleep 1; done; echo reached=$c`)
	code := regexp.MustCompile(`reached=(\d*)`)
	a.within(t, 45*time.Second, "heldbox-reached.png", "curl reaching later-api.test after Allow", func() bool {
		m := code.FindStringSubmatch(a.shell(t))
		return m != nil && m[1] == "200"
	}, func() string { return a.shell(t) })
}

func heldSeatFollows(t *testing.T, a, b heldPage) {
	a.ab(t, "open", strings.TrimSuffix(a.ab(t, "get", "url"), "/shell"))
	const watching = "You are watching the screen of Box api. | Take over"
	for _, p := range []heldPage{a, b} {
		p.within(t, 30*time.Second, "heldbox-seat-start.png", "the strip watching with Take over", func() bool { return p.strip(t) == watching }, func() string { return p.strip(t) })
	}
	a.ab(t, "click", "#screenhand")
	a.saw(t, 30*time.Second, "heldbox-seat-taker.png", "Hand back on the taker's page", func() bool { return strings.HasSuffix(a.strip(t), "| Hand back") }, func() string { return a.strip(t) })
	held := regexp.MustCompile(`(has|have) the screen\.( |$)`)
	b.within(t, 30*time.Second, "heldbox-seat-other.png", "the second page showing the seat held and no Take over", func() bool {
		s := b.strip(t)
		return held.MatchString(s) && !strings.HasSuffix(s, "| Take over")
	}, func() string { return b.strip(t) })
	a.ab(t, "click", "#screenhand")
	for _, p := range []heldPage{a, b} {
		p.within(t, 30*time.Second, "heldbox-seat-back.png", "Take over again after Hand back", func() bool { return p.strip(t) == watching }, func() string { return p.strip(t) })
	}
}

func heldSSHHere(t *testing.T, l *lazyTask, a heldPage) {
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	open := c.ssh(c.host, "sleep 600")
	must(t, open.Start())
	t.Cleanup(func() { _ = open.Process.Kill(); _ = open.Wait() })
	here := func() string { return a.section(t, "Here now") }
	sees := func(what string, ok func() bool) {
		t.Helper()
		if !waitFor(10*time.Second, ok) {
			t.Logf("Here now did not show %s live; reloading the page", what)
			a.ab(t, "reload")
		}
		a.within(t, 30*time.Second, "heldbox-ssh.png", what, ok, here)
	}
	sees("has ssh open", func() bool { return strings.Contains(here(), "has ssh open") })
	_ = open.Process.Kill()
	_ = open.Wait()
	sees("the ssh row gone", func() bool { return !strings.Contains(here(), "has ssh open") })
}
