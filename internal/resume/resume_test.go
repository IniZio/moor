package resume

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"testing"
	"time"
)

type cut struct {
	mu     sync.Mutex
	budget int
	ends   []net.Conn
}

type cutConn struct {
	net.Conn
	c *cut
}

func (c cutConn) Write(p []byte) (int, error) {
	c.c.mu.Lock()
	n := min(len(p), c.c.budget)
	c.c.budget -= n
	c.c.mu.Unlock()
	w, err := c.Conn.Write(p[:n])
	if err == nil && n < len(p) {
		for _, e := range c.c.ends {
			_ = e.Close()
		}
		err = io.ErrClosedPipe
	}
	return w, err
}

func pump(t *testing.T, s *Session, data []byte, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 1))
	for len(data) > 0 {
		n := min(len(data), 1+rng.IntN(40<<10))
		if _, err := s.Write(data[:n]); err != nil {
			t.Error(err)
			return
		}
		data = data[n:]
	}
	_ = s.Close()
}

func randomBytes(rng *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

// round attaches a and b over one pipe cut at a random byte offset, first
// trying a on a dead transport now and then. It reports whether the
// sessions finished.
func round(t *testing.T, rng *rand.Rand, a, b *Session) bool {
	if rng.IntN(5) == 0 {
		dead, other := net.Pipe()
		_ = other.Close()
		if err := a.Attach(dead); err == nil {
			t.Fatal("attach on a dead transport returned nil")
		}
	}
	c1, c2 := net.Pipe()
	k := &cut{budget: 1 + rng.IntN(16<<10), ends: []net.Conn{c1, c2}}
	if rng.IntN(20) == 0 {
		k.budget = 1 << 30
	}
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() { defer wg.Done(); errA = a.Attach(cutConn{c1, k}) }()
	go func() { defer wg.Done(); errB = b.Attach(cutConn{c2, k}) }()
	wg.Wait()
	_, _ = c1.Close(), c2.Close()
	return errA == nil || errB == nil
}

func TestCutAnywhere(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rng := rand.New(rand.NewPCG(seed, 0))
	id := NewID()
	cfg := Config{BufferCap: 16 << 10}
	a, b := NewSession(id, cfg), NewSession(id, cfg)
	aData, bData := randomBytes(rng, 200<<10), randomBytes(rng, 150<<10)
	go pump(t, a, aData, seed+1)
	go pump(t, b, bData, seed+2)
	var aGot, bGot []byte
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); aGot, _ = io.ReadAll(a) }()
	go func() { defer readers.Done(); bGot, _ = io.ReadAll(b) }()
	n := 1
	for ; !round(t, rng, a, b); n++ {
		if n > 5000 {
			t.Fatal("no progress")
		}
	}
	t.Logf("done after %d transports", n)
	readers.Wait()
	if !bytes.Equal(aGot, bData) || !bytes.Equal(bGot, aData) {
		t.Fatalf("bytes differ: a got %d of %d, b got %d of %d", len(aGot), len(bData), len(bGot), len(aData))
	}
}

// peer opens a raw transport to s and reads s's opening frame.
func peer(t *testing.T, s *Session, ack uint64) (net.Conn, Frame, chan error) {
	t.Helper()
	c1, c2 := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Attach(c1) }()
	open := mustRead(t, c2)
	mustWrite(t, c2, Frame{Type: TypeHello, Ack: ack, Payload: openingPayload(s.ID(), nil)})
	return c2, open, done
}

func mustRead(t *testing.T, c net.Conn) Frame {
	t.Helper()
	f, err := ReadFrame(c)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func mustWrite(t *testing.T, c net.Conn, f Frame) {
	t.Helper()
	if err := WriteFrame(c, f); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateAfterResumeDropped(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, open, done := peer(t, s, 0)
	if open.Type != TypeHello {
		t.Fatalf("first opening type %d", open.Type)
	}
	mustWrite(t, c, Frame{Type: TypeData, Seq: 1, Payload: []byte("ab")})
	_ = c.Close()
	<-done

	c, open, _ = peer(t, s, 0)
	if open.Type != TypeResume || open.Ack != 0 {
		t.Fatalf("resume opening %+v", open)
	}
	go func() { _, _ = io.Copy(io.Discard, c) }()
	mustWrite(t, c, Frame{Type: TypeData, Seq: 1, Payload: []byte("ab")})
	mustWrite(t, c, Frame{Type: TypeData, Seq: 2, Payload: []byte("cd")})
	mustWrite(t, c, Frame{Type: TypeClose, Seq: 3})
	got, _ := io.ReadAll(s)
	if string(got) != "abcd" {
		t.Fatalf("got %q", got)
	}
}

func TestFullBufferBlocksWriteUntilAck(t *testing.T) {
	s := NewSession(NewID(), Config{BufferCap: 4})
	c, _, _ := peer(t, s, 0)
	_, _ = s.Write([]byte("abcd"))
	wrote := make(chan struct{})
	go func() { _, _ = s.Write([]byte("e")); close(wrote) }()
	if f := mustRead(t, c); string(f.Payload) != "abcd" {
		t.Fatalf("first frame %q", f.Payload)
	}
	select {
	case <-wrote:
		t.Fatal("Write returned while the buffer was full")
	case <-time.After(50 * time.Millisecond):
	}
	mustWrite(t, c, Frame{Type: TypeAck, Ack: 1})
	<-wrote
	if f := mustRead(t, c); f.Seq != 2 || string(f.Payload) != "e" {
		t.Fatalf("second frame %+v", f)
	}
}

func TestResumeFromTrimmedAckIsError(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, _, done := peer(t, s, 0)
	_, _ = s.Write([]byte("abc"))
	mustRead(t, c)
	mustWrite(t, c, Frame{Type: TypeAck, Ack: 1})
	mustWrite(t, c, Frame{Type: TypePing, Ack: 1})
	if f := mustRead(t, c); f.Type != TypeAck {
		t.Fatalf("ping answered with type %d", f.Type)
	}
	_ = c.Close()
	<-done

	_, _, done = peer(t, s, 0)
	if err := <-done; !errors.Is(err, ErrTooOld) {
		t.Fatalf("err %v, want ErrTooOld", err)
	}
}

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	c       *fakeClock
	at      time.Time
	f       func()
	stopped bool
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *fakeClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{c: c, at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return t
}

func (t *fakeTimer) Stop() bool {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	kept := c.timers[:0]
	for _, t := range c.timers {
		switch {
		case t.stopped:
		case !t.at.After(c.now):
			due = append(due, t)
		default:
			kept = append(kept, t)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	for _, t := range due {
		t.f()
	}
}

func TestPingAndSilence(t *testing.T) {
	clk := &fakeClock{now: time.Unix(0, 0)}
	s := NewSession(NewID(), Config{Ping: 15 * time.Second, Silence: 45 * time.Second, Clock: clk})
	c, _, done := peer(t, s, 0)
	clk.Advance(15 * time.Second)
	if f := mustRead(t, c); f.Type != TypePing {
		t.Fatalf("type %d, want ping", f.Type)
	}
	mustWrite(t, c, Frame{Type: TypePing})
	if f := mustRead(t, c); f.Type != TypeAck {
		t.Fatalf("type %d, want ack", f.Type)
	}
	for range 2 {
		clk.Advance(15 * time.Second)
		if f := mustRead(t, c); f.Type != TypePing {
			t.Fatalf("type %d, want ping", f.Type)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("attach ended at 30 s of silence: %v", err)
	default:
	}
	clk.Advance(15 * time.Second)
	if err := <-done; !errors.Is(err, ErrSilent) {
		t.Fatalf("err %v, want ErrSilent", err)
	}
}
