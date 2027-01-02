package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/resume"
)

// budgetConn is one websocket that the relay drops once budget bytes have crossed it either way.
type budgetConn struct {
	net.Conn
	c      *websocket.Conn
	mu     sync.Mutex
	budget int
}

func (b *budgetConn) spend(n int) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n = min(n, b.budget)
	b.budget -= n
	return n
}

func (b *budgetConn) Read(p []byte) (int, error) {
	n, err := b.Conn.Read(p)
	if m := b.spend(n); m < n {
		_ = b.c.CloseNow()
		return m, io.ErrClosedPipe
	}
	return n, err //nolint:wrapcheck // io.EOF must reach the reader as itself
}

func (b *budgetConn) Write(p []byte) (int, error) {
	n := b.spend(len(p))
	w, err := b.Conn.Write(p[:n])
	if err == nil && n < len(p) {
		_ = b.c.CloseNow()
		err = io.ErrClosedPipe
	}
	return w, err
}

func (b *budgetConn) Close() error { return b.c.CloseNow() } //nolint:wrapcheck // a test's transport

// fakeRelay is the portal and the Box's relay in one. It treats every websocket alike: banner first, then the client's
// opening says whether to make a session or resume one. It drops each websocket after the next budget.
type fakeRelay struct {
	send    []byte
	budgets []int
	// away is how many redials the portal answers 503.
	away int
	// refusal is why the relay refuses an opening, and refuseFrom the first attach number it refuses.
	refusal    string
	refuseFrom uint64
	// bareLater makes every websocket after the first a bare SSH server.
	bareLater bool
	// hangsUp ends the Box's side once send is out, without waiting for ssh's.
	hangsUp bool
	got     chan []byte

	mu       sync.Mutex
	dials    int
	s        *resume.Session
	made     resume.Proof
	attaches []uint64
}

func (r *fakeRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Query().Get("resume") != "1" {
		http.Error(w, "no resume=1", http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	r.dials++
	later := r.dials > 1
	if later && r.away > 0 {
		r.away--
		r.mu.Unlock()
		http.Error(w, "the portal is restarting", http.StatusServiceUnavailable)
		return
	}
	budget := 1 << 30
	if len(r.budgets) > 0 {
		budget, r.budgets = r.budgets[0], r.budgets[1:]
	}
	r.mu.Unlock()
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	t := &budgetConn{Conn: websocket.NetConn(context.Background(), c, websocket.MessageBinary), c: c, budget: budget}
	defer func() { _ = t.Close() }()
	if later && r.bareLater {
		_, _ = io.WriteString(t, "SSH-2.0-OpenSSH_9.9\r\n")
		return
	}
	r.relay(t)
}

func (r *fakeRelay) relay(t *budgetConn) {
	if _, err := io.WriteString(t, resume.Banner); err != nil {
		return
	}
	f, err := resume.ReadFrame(t)
	if err != nil {
		return
	}
	s, err := r.join(f)
	if err != nil {
		_ = resume.WriteFrame(t, resume.Frame{Type: resume.TypeClose, Payload: []byte(err.Error())})
		return
	}
	var again bytes.Buffer
	_ = resume.WriteFrame(&again, f)
	_ = s.Attach(struct {
		io.Reader
		io.Writer
		io.Closer
	}{io.MultiReader(&again, t), t, t})
}

// join is the session the opening f makes or resumes, or why the relay refuses it.
func (r *fakeRelay) join(f resume.Frame) (*resume.Session, error) {
	id, raw, err := resume.ReadOpening(f)
	if err != nil {
		return nil, fmt.Errorf("relay: %w", err)
	}
	p, err := resume.CheckProof(id, raw)
	if err != nil {
		return nil, fmt.Errorf("relay: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refusal != "" && p.Attach >= r.refuseFrom {
		return nil, errors.New(r.refusal)
	}
	if f.Type == resume.TypeHello {
		r.make(id)
		r.made = p
	} else if r.s == nil || id != r.s.ID() || p.Box != r.made.Box || !bytes.Equal(p.Key, r.made.Key) || p.Attach <= r.attaches[len(r.attaches)-1] {
		return nil, errors.New("not the session's own opening")
	}
	r.attaches = append(r.attaches, p.Attach)
	return r.s, nil
}

func (r *fakeRelay) make(id resume.ID) {
	s := resume.NewSession(id, resume.Config{})
	r.s = s
	sent := make(chan struct{})
	go func() {
		_, _ = s.Write(r.send)
		if r.hangsUp {
			_ = s.Close()
		}
		close(sent)
	}()
	go func() {
		got, _ := io.ReadAll(s)
		<-sent
		_ = s.Close()
		r.got <- got
	}()
}

// sshEnv is a signed-in Env with an ssh key, whose redial waits are noted in waits and never slept.
func sshEnv(t *testing.T, portal string, in io.Reader) (Env, *bytes.Buffer, *bytes.Buffer, *[]time.Duration) {
	t.Helper()
	var out, errb bytes.Buffer
	env := Env{ConfigDir: filepath.Join(t.TempDir(), ".config"), In: in, Out: &out, Err: &errb, Getenv: func(string) string { return "" }}
	if err := env.save(session{Portal: portal}); err != nil {
		t.Fatal(err)
	}
	if err := makeSSHKey(env.sshKey()); err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	old := sshWait
	sshWait = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return ctx.Err() }
	t.Cleanup(func() { sshWait = old })
	return env, &out, &errb, &waits
}

func someBytes(seed uint64, n int) []byte {
	rng := rand.New(rand.NewPCG(seed, 0))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

// Two cuts in the middle, a portal that is away for one redial and a websocket cut inside the banner: every byte ssh wrote reaches the Box and every byte
// the Box wrote reaches ssh, each redial signs a higher attach number, and the wait doubles until one gets through.
func TestSSHStdioResumesAcrossCutsWithExactBytes(t *testing.T) {
	up, down := someBytes(1, 200<<10), someBytes(2, 150<<10)
	relay := &fakeRelay{send: down, budgets: []int{48 << 10, 4, 96 << 10}, away: 1, got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	env, out, errb, waits := sshEnv(t, srv.URL, bytes.NewReader(up))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 || ctx.Err() != nil {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := <-relay.got; !bytes.Equal(got, up) {
		t.Errorf("the Box got %d bytes that differ from the %d ssh wrote", len(got), len(up))
	}
	if !bytes.Equal(out.Bytes(), down) {
		t.Errorf("ssh got %d bytes that differ from the %d the Box wrote", out.Len(), len(down))
	}
	if want := []uint64{1, 4, 5}; !reflect.DeepEqual(relay.attaches, want) {
		t.Errorf("attach numbers %v, want %v", relay.attaches, want)
	}
	if relay.made.Box != "t12.moor" {
		t.Errorf("the proof names Box %q", relay.made.Box)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, time.Second}; !reflect.DeepEqual(*waits, want) {
		t.Errorf("waits %v, want %v", *waits, want)
	}
	if want := strings.Repeat("moor: reconnecting to t12.moor…\nmoor: reconnected\n", 2); errb.String() != want {
		t.Errorf("stderr %q, want %q", errb, want)
	}
}

// The Box's SSH server hanging up ends the carrier while ssh still holds its input open, or ssh would wait for ever.
func TestSSHStdioEndsWhenTheBoxHangsUp(t *testing.T) {
	relay := &fakeRelay{send: someBytes(7, 40<<10), hangsUp: true, got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	in, inW := io.Pipe()
	defer func() { _ = inW.Close() }()
	env, out, errb, _ := sshEnv(t, srv.URL, in)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 || ctx.Err() != nil {
		t.Fatalf("exit %d, %v: %s", code, ctx.Err(), errb)
	}
	if !bytes.Equal(out.Bytes(), relay.send) {
		t.Errorf("ssh got %d bytes that differ from the Box's %d", out.Len(), len(relay.send))
	}
}

// writerFunc is an output that hands each write to a func.
type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }

// A hang-up, which is how ssh ends its ProxyCommand, closes the session on the relay before the carrier exits.
func TestSSHStdioHangUpClosesTheSessionOnTheRelay(t *testing.T) {
	relay := &fakeRelay{send: []byte("SSH-2.0-OpenSSH_9.9\r\n"), got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	in, inW := io.Pipe()
	defer func() { _ = inW.Close() }()
	env, _, errb, _ := sshEnv(t, srv.URL, in)
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	env.Out = writerFunc(func([]byte) { hangUp() })

	if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 || errb.Len() > 0 {
		t.Errorf("exit %d: %s", code, errb)
	}
	select {
	case <-relay.got:
	case <-time.After(10 * time.Second):
		t.Error("the relay still keeps the session")
	}
}

// A hang-up while cut off exits at once and quietly, with no further dial.
func TestSSHStdioHangUpWhileCutOffExits(t *testing.T) {
	relay := &fakeRelay{send: someBytes(8, 64<<10), budgets: []int{8 << 10}, got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	env, _, errb, _ := sshEnv(t, srv.URL, bytes.NewReader(nil))
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	sshWait = func(ctx context.Context, _ time.Duration) error { hangUp(); return ctx.Err() }

	code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env)
	if code != 0 || errb.String() != "moor: reconnecting to t12.moor…\n" || relay.dials != 1 {
		t.Errorf("exit %d after %d dials: %q", code, relay.dials, errb)
	}
}

// silentAfter is a far side that opens with banner, calls then once the client is under way, and says no more.
func silentAfter(banner string, then func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		conn := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
		_, _ = io.WriteString(conn, banner)
		if banner == resume.Banner {
			f, _ := resume.ReadFrame(conn)
			_ = resume.WriteFrame(conn, f)
		} else {
			_, _ = conn.Read(make([]byte, 1))
		}
		then()
		_, _ = io.Copy(io.Discard, conn)
	})
}

// A far side that answers nothing more does not hold up a hang-up.
func TestSSHStdioHangUpLeavesASilentFarSide(t *testing.T) {
	old := sshBye
	sshBye = 10 * time.Millisecond
	t.Cleanup(func() { sshBye = old })
	for _, banner := range []string{resume.Banner, sshBanner} {
		t.Run(strings.TrimSpace(banner), func(t *testing.T) {
			ctx, hangUp := context.WithCancel(context.Background())
			defer hangUp()
			srv := httptest.NewServer(silentAfter(banner, hangUp))
			defer srv.Close()
			in, inW := io.Pipe()
			defer func() { _ = inW.Close() }()
			go func() { _, _ = inW.Write([]byte("x")) }()
			env, _, errb, _ := sshEnv(t, srv.URL, in)
			done := make(chan int, 1)
			go func() { done <- Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env) }()
			select {
			case code := <-done:
				if code != 0 || errb.Len() > 0 {
					t.Errorf("exit %d: %s", code, errb)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still running after the hang-up")
			}
		})
	}
}

// neverAnswers is a far side that says no word: with accept the websocket opens first, and then it calls then.
func neverAnswers(accept bool, then func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !accept {
			then()
			<-req.Context().Done()
			return
		}
		c, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		time.AfterFunc(50*time.Millisecond, then)
		_, _, _ = c.Read(context.Background())
	})
}

// A hang-up before the Box has said a word, as when a person gives up on a sleeping Box, exits quietly too.
func TestSSHStdioHangUpBeforeTheBoxAnswersExits(t *testing.T) {
	for name, accept := range map[string]bool{"while dialling": false, "before the first bytes": true} {
		t.Run(name, func(t *testing.T) {
			ctx, hangUp := context.WithCancel(context.Background())
			defer hangUp()
			srv := httptest.NewServer(neverAnswers(accept, hangUp))
			defer srv.Close()
			env, _, errb, _ := sshEnv(t, srv.URL, bytes.NewReader(nil))

			if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 || errb.Len() > 0 {
				t.Errorf("exit %d: %s", code, errb)
			}
		})
	}
}

// An answer that no redial can change ends the carrier at once with one line that says why, and never says reconnected.
func TestSSHStdioStopsAtAFinalAnswer(t *testing.T) {
	const cut = "moor: reconnecting to t12.moor…\n"
	for name, tc := range map[string]struct {
		relay *fakeRelay
		want  string
		waits int
	}{
		"refused on the first dial": {&fakeRelay{refusal: "too many sessions", refuseFrom: 1}, "moor: ssh: t12.moor refused this connection: too many sessions\n", 0},
		"refused on a redial": {
			&fakeRelay{refusal: "no such session", refuseFrom: 2, budgets: []int{8 << 10}},
			cut + "moor: ssh: t12.moor refused this connection: no such session\n", 1,
		},
		"a bare SSH server on a redial": {
			&fakeRelay{bareLater: true, budgets: []int{8 << 10}},
			cut + "moor: ssh: t12.moor no longer keeps this connection, so run ssh again\n", 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			relay := tc.relay
			relay.send, relay.got = someBytes(3, 64<<10), make(chan []byte, 1)
			srv := httptest.NewServer(relay)
			defer srv.Close()
			env, _, errb, waits := sshEnv(t, srv.URL, bytes.NewReader(someBytes(4, 64<<10)))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if errb.String() != tc.want || len(*waits) != tc.waits {
				t.Errorf("stderr %q after %d waits, want %q after %d", errb, len(*waits), tc.want, tc.waits)
			}
		})
	}
}

// A far side that opens with "SSH-2.0-" is an older runner's plain SSH server, carried byte for byte both ways.
func TestSSHStdioCarriesAPlainSSHServerUnchanged(t *testing.T) {
	hello, reply := []byte("SSH-2.0-OpenSSH_9.9\r\n"), someBytes(5, 40<<10)
	up := append([]byte("SSH-2.0-OpenSSH_9.6\r\n"), someBytes(6, 40<<10)...)
	got := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		conn := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
		_, _ = conn.Write(hello)
		b := make([]byte, len(up))
		_, _ = io.ReadFull(conn, b)
		got <- b
		_, _ = conn.Write(reply)
		_ = c.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	in, inW := io.Pipe()
	defer func() { _ = inW.Close() }()
	go func() { _, _ = inW.Write(up) }()
	env, out, errb, _ := sshEnv(t, srv.URL, in)

	if code := Run(context.Background(), []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if b := <-got; !bytes.Equal(b, up) {
		t.Error("the server got other bytes than ssh wrote")
	}
	if !bytes.Equal(out.Bytes(), append(hello, reply...)) {
		t.Errorf("ssh got %d bytes that differ from the server's %d", out.Len(), len(hello)+len(reply))
	}
}
