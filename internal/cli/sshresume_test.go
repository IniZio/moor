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
	"golang.org/x/crypto/ssh"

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

// fakeRelay is the portal and the Box's relay in one: it opens a session on the first websocket, resumes it on the
// later ones when the proof is good and its attach number rises, and drops each websocket after the next budget.
type fakeRelay struct {
	t       *testing.T
	send    []byte
	budgets []int
	refuse  int
	forget  bool

	mu       sync.Mutex
	key      ssh.PublicKey
	s        *resume.Session
	last     uint64
	attaches []uint64
	got      chan []byte
}

func (r *fakeRelay) verify(id resume.ID, proof []byte) error {
	n, err := resume.CheckProof(r.key, id, "t12.moor", proof)
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= r.last {
		r.t.Errorf("attach number %d after %d", n, r.last)
		return errors.New("attach number did not rise")
	}
	r.last = n
	r.attaches = append(r.attaches, n)
	return nil
}

func (r *fakeRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Query().Get("resume") != "1" {
		http.Error(w, "no resume=1", http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	if r.s != nil && r.refuse > 0 {
		r.refuse--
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
	bc := &budgetConn{Conn: websocket.NetConn(context.Background(), c, websocket.MessageBinary), c: c, budget: budget}
	if s, t := r.open(bc, req); s != nil {
		_ = s.Attach(t)
	}
}

// open is the session a websocket joins and the transport to attach it with: a new session on the first, else the
// one the opening names, or nil after answering UnknownSession.
func (r *fakeRelay) open(bc *budgetConn, req *http.Request) (*resume.Session, io.ReadWriteCloser) {
	r.mu.Lock()
	s := r.s
	if s == nil {
		defer r.mu.Unlock()
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(req.URL.Query().Get("key")))
		if err != nil {
			r.t.Error(err)
		}
		r.key = key
		r.s = resume.NewSession(resume.NewID(), resume.Config{Verify: r.verify})
		go func() {
			got, _ := io.ReadAll(r.s)
			r.got <- got
		}()
		go func() {
			_, _ = r.s.Write(r.send)
			_ = r.s.Close()
		}()
		return r.s, bc
	}
	r.mu.Unlock()
	f, err := resume.ReadFrame(bc)
	id, _ := resume.OpeningID(f)
	if err != nil || id != s.ID() || r.forget {
		_, _ = io.WriteString(bc, resume.UnknownSession)
		_ = bc.Close()
		return nil, nil
	}
	var again bytes.Buffer
	_ = resume.WriteFrame(&again, f)
	return s, struct {
		io.Reader
		io.Writer
		io.Closer
	}{io.MultiReader(&again, bc), bc, bc}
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

// Two cuts in the middle, and a portal that refuses one redial: every byte ssh wrote reaches the Box and every byte
// the Box wrote reaches ssh, each redial signs a higher attach number, and the wait doubles until one gets through.
func TestSSHStdioResumesAcrossCutsWithExactBytes(t *testing.T) {
	up, down := someBytes(1, 200<<10), someBytes(2, 150<<10)
	relay := &fakeRelay{t: t, send: down, budgets: []int{48 << 10, 96 << 10}, refuse: 1, got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	env, out, errb, waits := sshEnv(t, srv.URL, bytes.NewReader(up))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if code := Run(ctx, []string{"ssh", "--stdio", "t12.moor"}, env); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := <-relay.got; !bytes.Equal(got, up) {
		t.Errorf("the Box got %d bytes that differ from the %d ssh wrote", len(got), len(up))
	}
	if !bytes.Equal(out.Bytes(), down) {
		t.Errorf("ssh got %d bytes that differ from the %d the Box wrote", out.Len(), len(down))
	}
	if want := []uint64{1, 3, 4}; !reflect.DeepEqual(relay.attaches, want) {
		t.Errorf("attach numbers %v, want %v", relay.attaches, want)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, time.Second}; !reflect.DeepEqual(*waits, want) {
		t.Errorf("waits %v, want %v", *waits, want)
	}
	if want := strings.Repeat("moor: reconnecting to t12.moor…\nmoor: reconnected\n", 2); errb.String() != want {
		t.Errorf("stderr %q, want %q", errb, want)
	}
}

// A relay that no longer keeps the session ends the carrier at once with one line, with no more redials.
func TestSSHStdioStopsWhenTheSessionIsUnknown(t *testing.T) {
	relay := &fakeRelay{t: t, send: someBytes(3, 64<<10), budgets: []int{8 << 10}, forget: true, got: make(chan []byte, 1)}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	env, _, errb, waits := sshEnv(t, srv.URL, bytes.NewReader(someBytes(4, 64<<10)))

	if code := Run(context.Background(), []string{"ssh", "--stdio", "t12.moor"}, env); code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, errb)
	}
	if !strings.HasSuffix(errb.String(), "moor: ssh: t12.moor no longer keeps this connection\n") || len(*waits) != 1 {
		t.Errorf("stderr %q after %d waits", errb, len(*waits))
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
