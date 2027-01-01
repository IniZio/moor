package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxPageListsWhoHasSSHOpen(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(g.srv.URL, "http")+sshPath("api.moor"), &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"kai@example.com"}}})
	if err != nil {
		b := []byte{}
		if resp != nil {
			b, _ = io.ReadAll(resp.Body)
		}
		t.Fatalf("kai's ssh api.moor: %v %s", err, b)
	}
	defer func() { _ = c.CloseNow() }()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("SSH-2.0-x\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	_, mine := g.do(t, http.MethodGet, "/boxes/api", "text/html", "kai@example.com")
	wantIn(t, "kai's page of Box api", mine, "You", "ssh · main", "has ssh open")
	_, hers := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	wantIn(t, "Mia's page of Box api", hers, "ssh · main", "has ssh open")
	_ = c.Close(websocket.StatusNormalClosure, "")
	eventually(t, "kai's ssh row gone", func() bool {
		_, page := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
		return !strings.Contains(page, "has ssh open")
	})
}

// The replica without the held Box's link asks the one with it, once a page draw, who holds the screen and who has ssh
// open, and decides the screen strip's take or back by that answer too.
func TestTheBoxPageOnTheReplicaWithoutTheLinkNamesTheScreenHolderAndSSH(t *testing.T) {
	var asked atomic.Int32
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/terminal/box-1/here" {
			asked.Add(1)
		}
		writeJSON(w, http.StatusOK, hereAnswer{
			Screen: seatAnswer{Person: "kai@example.com", Name: "Kai"},
			SSH:    []conversation.SSHSession{{Person: "kai@example.com", Name: "Kai", Box: "main"}, {Person: "kai@example.com", Name: "Kai", Box: "main"}},
		})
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
	code, page := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
	if n := asked.Load(); code != http.StatusOK || n != 1 {
		t.Fatalf("Mia's page answered %d and asked the replica with the link %d times, want 200 and 1", code, n)
	}
	wantIn(t, "Mia's page of Box api on the replica without the link", page, "Kai", "has the screen", "ssh · main", "has ssh open, 2 sessions")
	if _, body := g.do(t, http.MethodPost, "/api/boxes/1/screen/hand?saw=back", "", "kai@example.com"); !strings.Contains(body, "\"act\":true") {
		t.Errorf("kai, who holds the screen on the replica with the link, was not told to hand it back: %s", body)
	}
}
