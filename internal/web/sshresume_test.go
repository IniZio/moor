package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

// awayLinks says the replica at holder holds every link.
type awayLinks struct {
	heldLinks
	holder string
}

func (l *awayLinks) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return l.holder, false, nil
}

func peerServer(t *testing.T, l openLinks) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: kaisBox(), Terms: l, SSH: l})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// resume=1 reaches the runner's side from the replica the person dialled and from the one it hops to, and a request
// without it asks for the plain connection.
func TestSSHAsksToResumeOnlyWhenTheRequestDoesHereAndAcrossTheHop(t *testing.T) {
	plain := "box-1 main " + heldSSHKey
	for query, want := range map[string]string{"": plain, "&resume=1": plain + " resume", "&resume=0": plain} {
		for _, hops := range []bool{false, true} {
			l := &heldLinks{}
			srv := peerServer(t, l)
			if hops {
				srv = peerServer(t, &awayLinks{holder: srv.URL})
			}
			carriesSSH(t, srv.URL, query)
			if len(l.asked) != 1 || l.asked[0] != want {
				t.Errorf("query %q, hops %v: asked %q, want %q", query, hops, l.asked, want)
			}
		}
	}
}

func carriesSSH(t *testing.T, url, query string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+sshPath("api.moor")+query, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"kai@example.com"}}})
	if err != nil {
		t.Fatalf("ssh api.moor with %q: %v", query, err)
	}
	defer func() { _ = c.CloseNow() }()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Read(ctx); err != nil || string(got) != "hi" {
		t.Fatalf("the bytes came back as %q %v", got, err)
	}
}
