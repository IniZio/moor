package e2e

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

// countPage fills the Box's display with one button that counts its clicks.
const countPage = "data:text/html,<body style=margin:0><button id=b style=position:fixed;inset:0;width:100%;height:100% " +
	"onclick=this.textContent=++n>0</button><script>var n=0</script>"

// screenAddressAs asks the portal for a signed address of the screen of Box main as the signed-in person, in mode.
func screenAddressAs(t *testing.T, l *lazyTask, person, mode string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+l.pt.addr+"/api/tasks/"+string(l.id)+"/box-screen/address?"+url.Values{"box": {"main"}, "mode": {mode}}.Encode(), nil)
	must(t, err)
	req.Header.Set(userHeader, person)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s's %s address: %s %v", person, mode, resp.Status, err)
	}
	return got.Address
}

// rfbViewer is one viewer of the Box's display through the portal's socket, past RFB 3.8's handshake.
type rfbViewer struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
	bpp  int
}

func openScreen(t *testing.T, l *lazyTask, person, mode string) *rfbViewer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws://"+l.pt.addr+screenAddressAs(t, l, person, mode), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"null"}}})
	must(t, err)
	if typ, b, err := c.Read(ctx); err != nil || typ != websocket.MessageText || string(b) != `{"ready":true}` {
		t.Fatalf("%s's screen opened with %v %q %v", person, typ, b, err)
	}
	conn := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	t.Cleanup(func() { _ = conn.Close() })
	v := &rfbViewer{t: t, conn: conn, r: bufio.NewReader(conn)}
	if first, err := v.r.ReadString('\n'); err != nil || !strings.HasPrefix(first, "RFB 003.008") {
		t.Fatalf("%s's screen began %q %v", person, first, err)
	}
	v.send([]byte("RFB 003.008\n"))
	v.read(int(v.read(1)[0]))
	v.send([]byte{1})
	v.read(4)
	v.send([]byte{1})
	init := v.read(20)
	v.bpp = int(init[4])
	v.read(int(binary.BigEndian.Uint32(v.read(4))))
	return v
}

// click presses and releases the left button mid-display, then waits for an update, which x11vnc sends once it has
// handled every message before the request.
func (v *rfbViewer) click() {
	for _, mask := range []byte{0, 1, 0} {
		v.send(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{5, mask}, 960), 540))
	}
	v.send([]byte{3, 0, 0, 0, 0, 0, 0, 1, 0, 1})
	for {
		switch kind := v.read(1)[0]; kind {
		case 0:
			v.read(1)
			for range binary.BigEndian.Uint16(v.read(2)) {
				r := v.read(12)
				v.read(int(binary.BigEndian.Uint16(r[4:6])) * int(binary.BigEndian.Uint16(r[6:8])) * v.bpp / 8)
			}
			return
		case 2:
		case 3:
			v.read(3)
			v.read(int(binary.BigEndian.Uint32(v.read(4))))
		default:
			v.t.Fatalf("server message type %d, want an update, a bell or cut text", kind)
		}
	}
}

func (v *rfbViewer) send(b []byte) {
	if _, err := v.conn.Write(b); err != nil {
		v.t.Fatalf("write to the screen: %v", err)
	}
}

func (v *rfbViewer) read(n int) []byte {
	b := make([]byte, n)
	if _, err := io.ReadFull(v.r, b); err != nil {
		v.t.Fatalf("read from the screen: %v", err)
	}
	return b
}

// Two signed-in people watch one task's real Box, whose browser shows a page that counts clicks. Ann's click as a
// watcher changes nothing; Mia takes the screen over and her click counts; once she hands it back her click as a watcher
// changes nothing again. The agent's screen shows each of moor's two lines once, and the task keeps both rows.
func TestOnlyThePersonHoldingTheScreenClicksTheBoxsPageAndTheAgentIsToldEachChangeOfHands(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	box := l.name("box")
	inBox := func(args ...string) string {
		t.Helper()
		env := []string{"exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", "-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", box}
		return mustRun(t, "docker", append(env, args...)...)
	}
	inBox("agent-browser", "open", countPage)
	count := func() string { return strings.TrimSpace(inBox("agent-browser", "get", "text", "#b")) }
	settled := func(want string) {
		t.Helper()
		time.Sleep(2 * time.Second)
		if got := count(); got != want {
			t.Fatalf("the page counted %q clicks, want %s", got, want)
		}
	}

	openScreen(t, l, "Ann", "watch").click()
	settled("0")
	mia := openScreen(t, l, "Mia", "steer")
	mia.click()
	eventually(t, 30*time.Second, "Mia's click counted", func() bool { return count() == "1" })
	_ = mia.conn.Close()
	eventually(t, 30*time.Second, "the screen handed back", func() bool { return len(l.rows(t, domain.KindScreenReturned)) == 1 })
	openScreen(t, l, "Mia", "watch").click()
	settled("1")

	for _, kind := range []domain.EventKind{domain.KindScreenTaken, domain.KindScreenReturned} {
		line := domain.ScreenLine(kind, "Mia", domain.MainBox)
		var heard int
		eventually(t, 30*time.Second, "the agent heard "+line, func() bool {
			heard = strings.Count(strings.ReplaceAll(screen(t, l.pt, l.id), "\n", ""), "standin heard: "+line)
			return heard >= 1
		})
		if rows := l.rows(t, kind); heard != 1 || len(rows) != 1 || !strings.Contains(string(rows[0].Data), `"by":"Mia"`) {
			t.Errorf("%s: the agent heard it %d times; rows %v", kind, heard, rows)
		}
	}
	l.cancel(t)
}
