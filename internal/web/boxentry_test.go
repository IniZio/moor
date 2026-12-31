package web

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// echoShells opens shells that echo what they are sent, and counts them.
type echoShells struct{ n atomic.Int32 }

func (e *echoShells) BoxShell(context.Context, domain.TaskID, domain.BoxName, wire.Size) (io.ReadWriteCloser, error) {
	e.n.Add(1)
	a, b := net.Pipe()
	go func() { _, _ = io.Copy(b, b) }()
	return a, nil
}

// entryHosts names host m1 and finds no machine by id, so a run page draws no offline note.
type entryHosts struct{ boxHosts }

func (entryHosts) Machine(context.Context, domain.RunnerID) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}

// entryRig is a portal for task 41 of kai, which works in kai's held Box api when inBox, and in a Box of its own when not.
type entryRig struct {
	srv    *httptest.Server
	links  *heldLinks
	shells *echoShells
}

func newEntryRig(t *testing.T, inBox bool) *entryRig {
	t.Helper()
	task := domain.Task{
		ID: "41", Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}, Prompt: "Fix the cart", StartedBy: "kai@example.com",
		State: domain.Running, Runner: "m1", LastSeq: 1, CreatedAt: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
	}
	k := kaisBox()
	if inBox {
		task.InBox, k.boxes[0].Task = k.boxes[0].Key, task.ID
	}
	rows := []domain.EventRow{boxRowOf(1, "main", domain.BoxReady)}
	g := &entryRig{links: &heldLinks{}, shells: &echoShells{}}
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Tasks: linkTasks{t: task, rows: rows}, Terms: g.links, SSH: g.links, Shells: g.shells, Screens: &echoScreens{},
		HeldBoxes: k, BoxList: boxesOf{{Task: task, Rows: rows}}, Machines: entryHosts{},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g
}

// dial opens the websocket of path as person, answering the refusal's status and body.
func (g *entryRig) dial(t *testing.T, path, person string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(g.srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {person}}})
	if err != nil {
		if resp == nil {
			t.Fatalf("%s dial %s: %v", person, path, err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return http.StatusSwitchingProtocols, ""
}

// shellOpened waits for the shell an upgraded socket opens after its upgrade.
func (g *entryRig) shellOpened() bool {
	for range 100 {
		if g.shells.n.Load() == 1 {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func (g *entryRig) do(t *testing.T, method, path, accept, person string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, g.srv.URL+path, http.NoBody)
	req.Header.Set("X-User", person)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestWhoeverSeesATaskEntersTheHeldBoxItWorksIn(t *testing.T) { miaEnters(t, newEntryRig(t, true)) }

func TestWhoeverSeesATaskEntersItsBoxOfItsOwn(t *testing.T) { miaEnters(t, newEntryRig(t, false)) }

// miaEnters checks Mia, who made no Box, gets a shell, an ssh connection and a screen of task 41, and its row in her list.
func miaEnters(t *testing.T, g *entryRig) {
	t.Helper()
	if code, body := g.dial(t, "/api/tasks/41/box-shell", "Mia"); code != http.StatusSwitchingProtocols || !g.shellOpened() {
		t.Errorf("Mia's shell answered %d %q", code, body)
	}
	if code, body := g.dial(t, sshPath("t41.moor"), "Mia"); code != http.StatusSwitchingProtocols || len(g.links.asked) != 1 {
		t.Errorf("Mia's ssh t41.moor answered %d %q, carried %v", code, body, g.links.asked)
	}
	if code, body := g.do(t, http.MethodPost, "/api/tasks/41/box-screen/address", "", "Mia"); code != http.StatusOK || !strings.Contains(body, "sig=") {
		t.Errorf("Mia's screen address answered %d %q", code, body)
	}
	if ssh := listedSSH(t, g, "Mia")["t41"]; ssh != "t41.moor" {
		t.Errorf("Mia's list gives task 41 ssh %q", ssh)
	}
}

func TestTheBoxByItsOwnNameStaysItsMakersWhileATaskWorksInIt(t *testing.T) {
	g := newEntryRig(t, true)
	if code, body := g.dial(t, sshPath("api.moor"), "Mia"); code != http.StatusNotFound || body != "no Box api.moor, or you may not enter it\n" {
		t.Errorf("Mia's ssh api.moor answered %d %q, want 404 for a Box not hers", code, body)
	}
	if len(g.links.asked) != 0 {
		t.Fatalf("Mia's refused ssh carried %v", g.links.asked)
	}
	if got := listedSSH(t, g, "Mia"); got["api"] != "" {
		t.Errorf("Mia's list gives Box api ssh %q, want none", got["api"])
	}
	if code, _ := g.dial(t, sshPath("api.moor"), "kai@example.com"); code != http.StatusSwitchingProtocols || len(g.links.asked) != 1 {
		t.Errorf("kai's ssh api.moor answered %d, carried %v", code, g.links.asked)
	}
}

// listedSSH is each row of GET /api/boxes as person reads it, by name, with the name it gives to ssh in.
func listedSSH(t *testing.T, g *entryRig, person string) map[string]string {
	t.Helper()
	code, body := g.do(t, http.MethodGet, "/api/boxes", "", person)
	var got struct{ Boxes []heldJSON }
	if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil {
		t.Fatalf("%s's list answered %d %s", person, code, body)
	}
	out := map[string]string{}
	for _, b := range got.Boxes {
		out[b.Name] = b.SSH
	}
	return out
}

func TestTheBoxesPageOffersTheWaysIntoAHeldBoxATaskWorksInToWhoeverSeesIt(t *testing.T) {
	g := newEntryRig(t, true)
	_, list := g.do(t, http.MethodGet, "/boxes", "text/html", "Mia")
	for _, l := range []string{"ssh t41.moor", `href="/tasks/41/box?box=main"`, `href="/tasks/41/screen?box=main"`} {
		if !strings.Contains(list, l) {
			t.Errorf("Mia's Boxes page lacks %s", l)
		}
	}
}

func TestTheTaskPageOffersTheBoxAndScreenOfAHeldBoxToWhoeverSeesTheTask(t *testing.T) {
	g := newEntryRig(t, true)
	code, page := g.do(t, http.MethodGet, "/tasks/41", "text/html", "Mia")
	if code != http.StatusOK || !strings.Contains(page, "Box api of kai") {
		t.Fatalf("Mia's page of task 41 answered %d without naming Box api of kai:\n%s", code, page)
	}
	for _, part := range []string{"box", "screen"} {
		tab := `href="/tasks/41/` + part + `"`
		if !strings.Contains(page, tab) {
			t.Errorf("Mia's page lacks %s: %q", tab, regexp.MustCompile(`href="/tasks/41[^"]*"`).FindAllString(page, -1))
		}
		if code, _ := g.do(t, http.MethodGet, "/tasks/41/"+part, "text/html", "Mia"); code != http.StatusOK {
			t.Errorf("Mia's /tasks/41/%s answered %d, want the tab", part, code)
		}
	}
}
