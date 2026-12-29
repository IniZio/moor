package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// viewersIn lists the x11vnc processes that run in container, past any that already exited.
func viewersIn(t *testing.T, container string) []string {
	t.Helper()
	var live []string
	for _, l := range strings.Split(mustRun(t, "docker", "exec", container, "ps", "-eo", "stat=,args="), "\n") {
		if f := strings.Fields(l); len(f) > 1 && !strings.HasPrefix(f[0], "Z") && f[1] == "x11vnc" {
			live = append(live, strings.TrimSpace(l))
		}
	}
	return live
}

// screenAddress asks the portal for a signed address of the screen of the task's Box main, as the Screen tab does for
// the signed-in Mia.
func screenAddress(t *testing.T, l *lazyTask) string {
	t.Helper()
	var got struct {
		Address string `json:"address"`
	}
	l.pt.call(t, http.MethodPost, "/api/tasks/"+string(l.id)+"/box-screen/address?box=main", nil, &got)
	return got.Address
}

// A person's signed address opens the real Box's display with no session: the stream starts with x11vnc's RFB greeting,
// and closing the socket ends that viewer's x11vnc in the Box.
func TestAScreenAddressReadsTheBoxsDisplayAndClosingItEndsTheViewerInTheBox(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://"+l.pt.addr+screenAddress(t, l), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"null"}}})
	must(t, err)
	defer func() { _ = c.CloseNow() }()
	if typ, b, err := c.Read(ctx); err != nil || typ != websocket.MessageText || string(b) != `{"ready":true}` {
		t.Fatalf("the screen opened with %v %q %v", typ, b, err)
	}
	var got []byte
	for len(got) < len("RFB 003.008") {
		typ, b, err := c.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			t.Fatalf("after %q the screen read %v %v", got, typ, err)
		}
		got = append(got, b...)
	}
	if !strings.HasPrefix(string(got), "RFB 003.008") {
		t.Fatalf("the screen's first bytes are %q, want x11vnc's RFB greeting", got)
	}
	if v := viewersIn(t, l.name("box")); len(v) != 1 || !strings.Contains(v[0], "-viewonly") {
		t.Fatalf("while one person watches the Box runs viewers %q, want one watch-only x11vnc", v)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	eventually(t, 30*time.Second, "the viewer's x11vnc ended in the Box", func() bool { return len(viewersIn(t, l.name("box"))) == 0 })
	l.cancel(t)
}
