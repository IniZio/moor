package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

// boxPageRig is a portal with kai's held Box api, id 1, in state, with task 41 of kai working in it, and a Box of task 7
// of its own.
func boxPageRig(t *testing.T, state domain.HeldBoxState) (*entryRig, *echoScreens) {
	t.Helper()
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: state, Task: "41", SleepAfter: time.Hour, CreatedAt: at}}}
	in := domain.Task{
		ID: "41", Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}, Prompt: "Fix the cart", StartedBy: "kai@example.com",
		State: domain.Running, Runner: "m1", LastSeq: 1, CreatedAt: at, InBox: "box-1", Harness: "claude",
	}
	own := domain.Task{
		ID: "7", Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}, Prompt: "Rotate keys", StartedBy: "mia@example.com",
		State: domain.Running, Runner: "m1", LastSeq: 1, CreatedAt: at,
	}
	rows := []domain.EventRow{boxRowOf(1, "main", domain.BoxReady)}
	g := &entryRig{links: &heldLinks{}, shells: &echoShells{}}
	screens := &echoScreens{}
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Tasks: linkTasks{t: in, rows: rows, outs: []domain.Output{{OutputData: domain.OutputData{Kind: domain.OutputPullRequest, URL: "https://forge.example/acme/shop/pull/57", Draft: true}}}}, Terms: g.links, SSH: g.links, Shells: g.shells, Screens: screens,
		HeldBoxes: k, BoxList: boxesOf{{Task: in, Rows: rows}, {Task: own, Rows: rows}}, Machines: entryHosts{},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g, screens
}

// firstWord dials path as person and answers the first text message the socket sends, empty when it sends none in time.
func (g *entryRig) firstWord(t *testing.T, path, person string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(g.srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {person}}})
	if err != nil {
		t.Fatalf("%s dial %s: %v", person, path, err)
	}
	defer func() { _ = c.CloseNow() }()
	typ, b, err := c.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		return ""
	}
	return string(b)
}

// screenAddress asks for an address of mode as person, answering the status and the address.
func (g *entryRig) screenAddress(t *testing.T, path, mode, person string) (int, string) {
	t.Helper()
	code, body := g.do(t, http.MethodPost, path+"?mode="+mode, "", person)
	var got screenAddressReply
	_ = json.Unmarshal([]byte(body), &got)
	return code, got.Address
}

func TestOnlyTheMakerOfAHeldBoxTakesOverItsScreenOrOpensAShellInIt(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	if code, addr := g.screenAddress(t, "/api/boxes/1/screen/address", "watch", "mia@example.com"); code != http.StatusOK || !strings.Contains(addr, "/api/tasks/box-1/box-screen?") {
		t.Errorf("Mia's watch answered %d %q, want an address of Box api's own key", code, addr)
	}
	if code, addr := g.screenAddress(t, "/api/boxes/1/screen/address", "steer", "mia@example.com"); code != http.StatusForbidden || addr != "" {
		t.Errorf("Mia's take-over answered %d %q, want refused", code, addr)
	}
	if code, _ := g.dial(t, "/api/boxes/1/shell", "mia@example.com"); code != http.StatusForbidden || g.shells.n.Load() != 0 {
		t.Errorf("Mia's shell answered %d and opened %d shells, want refused with none", code, g.shells.n.Load())
	}
	if code, addr := g.screenAddress(t, "/api/boxes/api/screen/address", "steer", "kai@example.com"); code != http.StatusOK || !strings.Contains(addr, "mode=steer") {
		t.Errorf("kai's take-over answered %d %q", code, addr)
	}
	if code, body := g.dial(t, "/api/boxes/api/shell", "kai@example.com"); code != http.StatusSwitchingProtocols || !g.shellOpened() {
		t.Errorf("kai's shell answered %d %q", code, body)
	}
}

func TestMiaCannotReachKaisHeldBoxByItsNameWhichIsKaisAlone(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	if code, _ := g.do(t, http.MethodPost, "/api/boxes/api/screen/address", "", "mia@example.com"); code != http.StatusNotFound {
		t.Errorf("Mia's address of Box api by name answered %d, want 404: the name is kai's", code)
	}
}

func TestTheScreenOfAHeldBoxOpensOnItsSignedAddress(t *testing.T) {
	g, screens := boxPageRig(t, domain.HeldBoxRunning)
	_, addr := g.screenAddress(t, "/api/boxes/1/screen/address", "watch", "mia@example.com")
	if got := g.firstWord(t, addr, "mia@example.com"); got != "{\"ready\":true}" {
		t.Fatalf("the screen socket said %q first, want ready", got)
	}
	if opened := screens.opened(); len(opened) != 1 || opened[0].steer {
		t.Errorf("opened %d screens, want one that watches", len(opened))
	}
}

func TestAnAsleepHeldBoxSaysStartWakesItAndOpensNoScreenOrShell(t *testing.T) {
	g, screens := boxPageRig(t, domain.HeldBoxAsleep)
	want := "Box api is asleep, Start wakes it"
	if got := g.firstWord(t, "/api/boxes/api/shell", "kai@example.com"); !strings.Contains(got, want) {
		t.Errorf("the shell of an asleep Box said %q, want %q", got, want)
	}
	_, addr := g.screenAddress(t, "/api/boxes/1/screen/address", "watch", "mia@example.com")
	if got := g.firstWord(t, addr, "mia@example.com"); !strings.Contains(got, want) {
		t.Errorf("the screen of an asleep Box said %q, want %q", got, want)
	}
	if g.shells.n.Load() != 0 || len(screens.opened()) != 0 {
		t.Errorf("an asleep Box opened %d shells and %d screens", g.shells.n.Load(), len(screens.opened()))
	}
	_, page := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
	wantIn(t, "kai's page of asleep Box api", page, want+".", "data-runs=\"false\"", ">Start</button>")
}

func TestTheBoxPageOfAHeldBoxShowsWhoIsHereItsTasksAndItsTabs(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	code, page := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	if code != http.StatusOK {
		t.Fatalf("Mia's page of Box 1 answered %d", code)
	}
	wantIn(t, "Mia's page of Box api", page,
		"claude · Fix the cart", "href=\"/tasks/41\"", ">Result<", "Draft PR #57", "href=\"https://forge.example/acme/shop/pull/57\"", "acme/shop", "task 41&#39;s repository settings",
		"data-address=\"/api/boxes/1/screen/address\"", "href=\"/boxes/1/shell\"")
	if strings.Contains(page, "Take over") || strings.Contains(page, ">Delete</button>") || strings.Contains(page, ">New task<") {
		t.Errorf("Mia's page of kai's Box offers a take-over or Delete")
	}
	_, shell := g.do(t, http.MethodGet, "/boxes/1/shell", "text/html", "mia@example.com")
	wantIn(t, "Mia's Shell tab of Box api", shell, "who made Box api, opens a shell in it.", "data-runs=\"false\"")
	_, mine := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
	wantIn(t, "kai's page of Box api", mine, "yours", "Take over", ">Delete</button>", ">Sleep</button>", ">New task<", "name=\"box\" value=\"api\"", "name=\"wait\" value=\"1\"")
	_, list := g.do(t, http.MethodGet, "/boxes", "text/html", "mia@example.com")
	wantIn(t, "Mia's Boxes page", list, "href=\"/boxes/1\"", "href=\"/boxes/1/screen\"", "href=\"/boxes/t7\"")
}

func TestTheBoxPageOfATasksOwnBoxUsesTheTasksScreenAndShell(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	_, page := g.do(t, http.MethodGet, "/boxes/t7/shell", "text/html", "mia@example.com")
	wantIn(t, "Mia's page of Box t7", page, "href=\"/tasks/7\"", "data-shell=\"/api/tasks/7/box-shell\"", "data-runs=\"true\"")
	if code, _ := g.do(t, http.MethodGet, "/boxes/t99", "text/html", "mia@example.com"); code != http.StatusNotFound {
		t.Errorf("the page of a Box nobody has answered %d, want 404", code)
	}
}
