package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type fakeBoxLines map[domain.TaskID][]domain.HostAllow

func (f fakeBoxLines) BoxHosts(_ context.Context, key domain.TaskID) ([]domain.HostAllow, error) {
	if key == "bad" {
		return nil, errors.New("does not read")
	}
	return f[key], nil
}

func boxReachRig(t *testing.T, lines BoxLinesReader) *entryRig {
	t.Helper()
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, Task: "41", SleepAfter: time.Hour, CreatedAt: at}}}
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
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Tasks: linkTasks{t: in, rows: rows}, Terms: g.links, SSH: g.links, Shells: g.shells, Screens: &echoScreens{},
		HeldBoxes: k, BoxList: boxesOf{{Task: in, Rows: rows}, {Task: own, Rows: rows}}, Machines: entryHosts{},
		BoxLines: lines,
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g
}

func hostOf(name string, allow ...domain.Entry) domain.HostAllow {
	hp, err := domain.ParseHostPort(name)
	if err != nil {
		panic(err)
	}
	return domain.HostAllow{Host: hp, Allow: allow}
}

func TestBoxHostsShowInMayReachOfBothKindsOfBox(t *testing.T) {
	g := boxReachRig(t, fakeBoxLines{
		"box-1": {hostOf("docs.example.org", domain.DefaultHostAllow()...)},
		"7":     {hostOf("status.example.org", domain.Entry{Methods: []domain.Method{"POST"}, Path: "/hook"})},
	})
	_, held := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	wantIn(t, "Mia's page of held Box 1", held, "docs.example.org", "this Box")
	_, own := g.do(t, http.MethodGet, "/boxes/t7", "text/html", "mia@example.com")
	wantIn(t, "Mia's page of Box t7", own, "status.example.org", "POST", "this Box")
}

func TestABoxWhoseLinesDoNotReadStillShowsItsPage(t *testing.T) {
	g := boxReachRig(t, fakeBoxLines{})
	if code, _ := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com"); code != http.StatusOK {
		t.Errorf("the page answered %d", code)
	}
	g = boxReachRig(t, nil)
	if code, _ := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com"); code != http.StatusOK {
		t.Errorf("the page with no reader answered %d", code)
	}
}
