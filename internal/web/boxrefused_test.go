package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type refusedKeeper struct {
	BoxSpecKeeper
	list []domain.BlockedRequest
}

func (k refusedKeeper) BoxBlocked(context.Context, domain.Person, string) ([]domain.BlockedRequest, error) {
	return k.list, nil
}

func TestBoxPageListsRefusedHostsWithAllowForItsMakerAlone(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	mk := func(id domain.BlockedID, host string) domain.BlockedRequest {
		return domain.BlockedRequest{ID: id, Task: "box-1", Proxy: domain.BoxProxy, Host: host, Port: 443, Method: "GET", Path: "/css", Entry: "GET /css", Reason: domain.DenyHost, Count: 3, FirstAt: at, LastAt: at}
	}
	in := domain.Task{ID: "41", Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}, Prompt: "Fix", StartedBy: "kai@example.com", State: domain.Running, Runner: "m1", LastSeq: 1, CreatedAt: at, InBox: "box-1"}
	rows := []domain.EventRow{boxRowOf(1, "main", domain.BoxReady)}
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, Task: "41", CreatedAt: at}}}
	g := &entryRig{links: &heldLinks{}, shells: &echoShells{}}
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Tasks: linkTasks{t: in, rows: rows}, Terms: g.links, SSH: g.links, Shells: g.shells, Screens: &echoScreens{},
		HeldBoxes: k, BoxList: boxesOf{{Task: in, Rows: rows}}, Machines: entryHosts{},
		BoxSpecs: refusedKeeper{list: []domain.BlockedRequest{mk(7, "fonts.example.com"), mk(8, "cdn.example.com")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	page := func(person string) string {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/boxes/api", nil)
		req.Header.Set("X-User", person)
		if person != "kai@example.com" {
			req.URL.Path = "/boxes/1"
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	mine := page("kai@example.com")
	for _, want := range []string{refusedHeading, "fonts.example.com", "cdn.example.com", "3 times", ">Allow<", ">Dismiss<", "/boxes/api/blocked/7"} {
		if !strings.Contains(mine, want) {
			t.Errorf("the maker's page lacks %q", want)
		}
	}
	if theirs := page("mia@example.com"); strings.Contains(theirs, refusedHeading) || strings.Contains(theirs, ">Allow<") {
		t.Error("a person who did not make the Box is shown its refused requests or an Allow")
	}
}
