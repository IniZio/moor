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

const (
	notFoundBody = "404 page not found\n"
	noTaskBox    = "no Box t41.moor, or you may not enter it\n"
)

func TestOnlyTheOwnerOfTheHeldBoxATaskWorksInGetsAShellInIt(t *testing.T) {
	g := newEntryRig(t, true)
	if code, body := g.dial(t, "/api/tasks/41/box-shell", "Mia"); code != http.StatusNotFound || body != notFoundBody {
		t.Errorf("Mia's shell in task 41 answered %d %q, want 404 %q as for a task she cannot see", code, body, notFoundBody)
	}
	if n := g.shells.n.Load(); n != 0 {
		t.Fatalf("Mia's refused shell opened %d shells", n)
	}
	if code, _ := g.dial(t, "/api/tasks/41/box-shell", "kai@example.com"); code != http.StatusSwitchingProtocols || !g.shellOpened() {
		t.Errorf("kai's shell answered %d with %d shells open", code, g.shells.n.Load())
	}
}

func TestOnlyTheOwnerOfTheHeldBoxATaskWorksInSshsInByTheTasksName(t *testing.T) {
	g := newEntryRig(t, true)
	if code, body := g.dial(t, sshPath("t41.moor"), "Mia"); code != http.StatusNotFound || body != noTaskBox {
		t.Errorf("Mia's ssh t41.moor answered %d %q, want 404 %q", code, body, noTaskBox)
	}
	if len(g.links.asked) != 0 {
		t.Fatalf("Mia's refused ssh carried %v", g.links.asked)
	}
	if code, _ := g.dial(t, sshPath("t41.moor"), "kai@example.com"); code != http.StatusSwitchingProtocols || len(g.links.asked) != 1 {
		t.Errorf("kai's ssh t41.moor answered %d, carried %v", code, g.links.asked)
	}
}

func TestOnlyTheOwnerOfTheHeldBoxATaskWorksInGetsAScreenAddress(t *testing.T) {
	g := newEntryRig(t, true)
	if code, body := g.do(t, http.MethodPost, "/api/tasks/41/box-screen/address", "", "Mia"); code != http.StatusNotFound || body != notFoundBody {
		t.Errorf("Mia's screen address answered %d %q, want 404 %q", code, body, notFoundBody)
	}
	if code, body := g.do(t, http.MethodPost, "/api/tasks/41/box-screen/address", "", "kai@example.com"); code != http.StatusOK || !strings.Contains(body, "sig=") {
		t.Errorf("kai's screen address answered %d %s", code, body)
	}
}

func TestATaskInABoxOfItsOwnIsEnteredByWhoeverSeesIt(t *testing.T) {
	g := newEntryRig(t, false)
	if code, body := g.dial(t, "/api/tasks/41/box-shell", "Mia"); code != http.StatusSwitchingProtocols || !g.shellOpened() {
		t.Errorf("Mia's shell answered %d %q", code, body)
	}
	if code, body := g.dial(t, sshPath("t41.moor"), "Mia"); code != http.StatusSwitchingProtocols {
		t.Errorf("Mia's ssh answered %d %q", code, body)
	}
	if code, body := g.do(t, http.MethodPost, "/api/tasks/41/box-screen/address", "", "Mia"); code != http.StatusOK {
		t.Errorf("Mia's screen address answered %d %q", code, body)
	}
	if ssh := listedSSH(t, g, "Mia")["t41"]; ssh != "t41.moor" {
		t.Errorf("Mia's list gives task 41 ssh %q", ssh)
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

func TestTheBoxesListGivesTheWayIntoAHeldBoxATaskWorksInToItsOwnerAlone(t *testing.T) {
	g := newEntryRig(t, true)
	if got := listedSSH(t, g, "Mia"); len(got) != 2 || got["t41"] != "" || got["api"] != "" {
		t.Errorf("Mia's list gives ssh %v, want rows t41 and api with none", got)
	}
	if got := listedSSH(t, g, "kai@example.com"); got["t41"] != "t41.moor" {
		t.Errorf("kai's list gives ssh %v", got)
	}
	links := []string{"ssh t41.moor", `href="/tasks/41/box?box=main"`, `href="/tasks/41/screen?box=main"`}
	_, mia := g.do(t, http.MethodGet, "/boxes", "text/html", "Mia")
	_, kai := g.do(t, http.MethodGet, "/boxes", "text/html", "kai@example.com")
	for _, l := range links {
		if strings.Contains(mia, l) {
			t.Errorf("Mia's Boxes page offers %s", l)
		}
		if !strings.Contains(kai, l) {
			t.Errorf("kai's Boxes page lacks %s", l)
		}
	}
}

func TestTheTaskPageOffersTheBoxAndScreenOfAHeldBoxToItsOwnerAloneAndNamesTheBoxToAll(t *testing.T) {
	g := newEntryRig(t, true)
	tabs := []string{`href="/tasks/41/box"`, `href="/tasks/41/screen"`}
	code, mia := g.do(t, http.MethodGet, "/tasks/41", "text/html", "Mia")
	if code != http.StatusOK || !strings.Contains(mia, "Box api of kai") {
		t.Fatalf("Mia's page of task 41 answered %d without naming Box api of kai:\n%s", code, mia)
	}
	_, kai := g.do(t, http.MethodGet, "/tasks/41", "text/html", "kai@example.com")
	for _, tab := range tabs {
		if strings.Contains(mia, tab) {
			t.Errorf("Mia's page offers %s", tab)
		}
		if !strings.Contains(kai, tab) {
			t.Errorf("kai's page lacks %s: %q", tab, regexp.MustCompile(`href="/tasks/41[^"]*"`).FindAllString(kai, -1))
		}
	}
	for _, part := range []string{"box", "screen"} {
		if code, _ := g.do(t, http.MethodGet, "/tasks/41/"+part, "text/html", "Mia"); code != http.StatusSeeOther {
			t.Errorf("Mia's /tasks/41/%s answered %d, want a redirect off the tab", part, code)
		}
	}
}
