package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// heldSeatRig is a portal with kai's held Box api, id 1, running with no task in it, the case whose seat no row tells.
func heldSeatRig(t *testing.T) *entryRig {
	t.Helper()
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, SleepAfter: time.Hour, CreatedAt: at}}}
	g := &entryRig{links: &heldLinks{}, shells: &echoShells{}}
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key"), Poll: 10 * time.Millisecond}, Deps{
		Tasks: linkTasks{}, Terms: g.links, SSH: g.links, Shells: g.shells, Screens: &echoScreens{}, HeldBoxes: k, BoxList: boxesOf{}, Machines: entryHosts{},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g
}

const (
	takeOver = `data-mode="steer">Take over</button>`
	handBack = `data-mode="watch">Hand back</button>`
)

func TestOnceTheMakerTakesOverAHeldBoxsScreenHerPageOffersHandBackAndOthersSeeItHeld(t *testing.T) {
	g := heldSeatRig(t)
	_, before := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	stamp := boxStampIn(t, before)
	_, addr := g.screenAddress(t, "/api/boxes/api/screen/address", "steer", "kai@example.com")
	if code, _ := g.dial(t, addr, "kai@example.com"); code != http.StatusSwitchingProtocols {
		t.Fatalf("kai's steering screen answered %d", code)
	}
	eventually(t, "kai holds the seat", func() bool {
		_, page := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
		return strings.Contains(page, "has the screen")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, mine := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
	wantIn(t, "kai's page while he holds the screen", mine, handBack, `data-held="You have the screen."`)
	if strings.Contains(mine, takeOver) {
		t.Errorf("kai's page still offers Take over while he holds the screen")
	}
	_, hers := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	wantIn(t, "Mia's page while kai holds the screen", hers, `has the screen."`)
	if strings.Contains(hers, takeOver) || strings.Contains(hers, handBack) {
		t.Errorf("Mia's page offers the seat's button, which only its maker has")
	}
	if ev := g.firstEvent(ctx, t, "/api/boxes/1/events?since="+stamp, "mia@example.com"); ev != "box" {
		t.Errorf("the page's stream told %q after the take over, want box", ev)
	}
}

// The replica without the link draws the strip from the holder the replica with it names.
func TestTheFarReplicasBoxPageDrawsTheStripFromTheSeatItAsksOf(t *testing.T) {
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, hereAnswer{Screen: seatAnswer{Person: "kai@example.com", Name: "Kai"}})
	}))
	t.Cleanup(link.Close)
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, SleepAfter: time.Hour, CreatedAt: at}}}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", ScreenKey: []byte("screen key")}, Deps{
		Tasks: linkTasks{}, Terms: farTerms{holder: link.URL}, Screens: &echoScreens{}, HeldBoxes: k, BoxList: boxesOf{}, Machines: entryHosts{},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := &entryRig{srv: httptest.NewServer(h)}
	t.Cleanup(g.srv.Close)
	_, mine := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
	wantIn(t, "kai's page on the far replica", mine, handBack, `data-held="You have the screen."`)
	_, hers := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	wantIn(t, "Mia's page on the far replica", hers, `data-held="Kai has the screen."`)
	if strings.Contains(hers, takeOver) {
		t.Errorf("Mia's page on the far replica offers Take over")
	}
}

// boxStampIn is the stamp the Box page's stream starts from.
func boxStampIn(t *testing.T, page string) string {
	t.Helper()
	const at = "/events?since="
	i := strings.Index(page, at)
	if i < 0 {
		t.Errorf("the Box page follows no stream")
		return ""
	}
	rest := page[i+len(at):]
	return rest[:strings.IndexByte(rest, '"')]
}

// firstEvent is the type of the first event the stream at path sends person.
func (g *entryRig) firstEvent(ctx context.Context, t *testing.T, path, person string) string {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, g.srv.URL+path, http.NoBody)
	req.Header.Set("X-User", person)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
		if ev, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			return ev
		}
	}
	return ""
}
