package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// An ssh open into a held Box is listed under the Box's key while the connection lasts, and not after.
func TestAnOpenSSHIsListedUntilItCloses(t *testing.T) {
	here := &conversation.SSHHere{}
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: kaisBox(), Terms: &heldLinks{}, SSH: &heldLinks{}, SSHHere: here})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+sshPath("api.moor"), &websocket.DialOptions{HTTPHeader: map[string][]string{"X-User": {"kai@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	waitFor(t, func() bool { return len(here.List("box-1")) == 1 })
	if got := here.List("box-1")[0]; got.Person != "kai@example.com" || got.Box != domain.MainBox {
		t.Fatalf("listed %+v", got)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return len(here.List("box-1")) == 0 })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("the condition never held")
}
