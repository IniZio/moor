package sshrelay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/IniZio/moor/internal/resume"
)

const banner = "SSH-2.0-fake\r\n"

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
	c       *fakeClock
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *fakeClock) AfterFunc(d time.Duration, f func()) resume.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{at: c.now.Add(d), f: f, c: c}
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
	var due, kept []*fakeTimer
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

// fakeSSHD speaks the SSH-2.0 banner, then echoes.
func fakeSSHD(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = io.WriteString(c, banner)
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String()
}

type rig struct {
	r        *Relay
	clk      *fakeClock
	detached chan struct{}
}

func newRig(t *testing.T) *rig {
	clk := &fakeClock{now: time.Unix(0, 0)}
	g := &rig{clk: clk, detached: make(chan struct{}, 16)}
	g.r = New(Config{Target: fakeSSHD(t), Clock: clk})
	g.r.onDetach = func() { g.detached <- struct{}{} }
	return g
}

func (g *rig) ticks(n int) {
	for range n {
		g.clk.Advance(DefaultTick)
	}
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type client struct {
	t      *testing.T
	s      *resume.Session
	signer ssh.Signer
	n      uint64
	conn   net.Conn
	done   chan error
}

func newClient(t *testing.T) *client {
	c := &client{t: t, signer: newSigner(t)}
	c.s = resume.NewSession(resume.NewID(), resume.Config{Proof: func(id resume.ID) []byte {
		c.n++
		p, err := resume.Prove(c.signer, id, c.n, "box-1")
		if err != nil {
			t.Error(err)
		}
		return p
	}})
	return c
}

// attach reads the relay's banner, then attaches, as moor ssh does.
func (c *client) attach(g *rig) {
	c.t.Helper()
	a, b := net.Pipe()
	c.conn, c.done = a, make(chan error, 1)
	go g.r.handle(b)
	readBanner(c.t, a)
	go func() { c.done <- c.s.Attach(a) }()
}

func readBanner(t *testing.T, r io.Reader) {
	t.Helper()
	b := make([]byte, len(resume.Banner))
	if _, err := io.ReadFull(r, b); err != nil || string(b) != resume.Banner {
		t.Fatalf("banner %q, %v", b, err)
	}
}

// cut drops the transport and waits until the relay has let go of it.
func (c *client) cut(g *rig) {
	_ = c.conn.Close()
	<-c.done
	<-g.detached
}

func (c *client) read(n int) []byte {
	c.t.Helper()
	b := make([]byte, n)
	if _, err := io.ReadFull(c.s, b); err != nil {
		c.t.Fatal(err)
	}
	return b
}

func (c *client) echo(msg string) {
	c.t.Helper()
	if _, err := c.s.Write([]byte(msg)); err != nil {
		c.t.Fatal(err)
	}
	if got := string(c.read(len(msg))); got != msg {
		c.t.Fatalf("echo %q, want %q", got, msg)
	}
}

// refused attaches and expects the relay to turn the opening down.
func (c *client) refused(g *rig) {
	c.t.Helper()
	c.attach(g)
	select {
	case err := <-c.done:
		if !errors.Is(err, resume.ErrRefused) {
			c.t.Fatalf("attach err %v, want a refusal", err)
		}
	case <-time.After(5 * time.Second):
		c.t.Fatal("relay accepted the attach")
	}
}

func TestCreateCutResumeExactBytes(t *testing.T) {
	g := newRig(t)
	c := newClient(t)
	c.attach(g)
	if got := string(c.read(len(banner))); got != banner {
		t.Fatalf("banner %q", got)
	}
	data := make([]byte, 300<<10)
	for i := range data {
		data[i] = byte(mrand.Uint32())
	}
	go func() { _, _ = c.s.Write(data) }()
	got := c.read(100 << 10)
	c.cut(g)
	c.attach(g)
	got = append(got, c.read(len(data)-len(got))...)
	if !bytes.Equal(got, data) {
		t.Fatal("echoed bytes differ after resume")
	}
	_ = c.s.Close()
	if rest, _ := io.ReadAll(c.s); len(rest) != 0 {
		t.Fatalf("%d bytes past the end", len(rest))
	}
	<-c.done
	<-g.detached
	c.refused(g)
}

func TestWrongKeyRefused(t *testing.T) {
	g := newRig(t)
	c := newClient(t)
	c.attach(g)
	c.read(len(banner))
	c.cut(g)
	own := c.signer
	c.signer = newSigner(t)
	c.refused(g)
	c.signer = own
	c.attach(g)
	c.echo("still mine")
}

func TestReplayedAttachNumberRefused(t *testing.T) {
	g := newRig(t)
	c := newClient(t)
	c.attach(g)
	c.read(len(banner))
	c.cut(g)
	c.attach(g)
	c.echo("second")
	c.cut(g)
	c.n = 1
	c.refused(g)
	c.attach(g)
	c.echo("third")
}

func TestDetachedSessionExpires(t *testing.T) {
	g := newRig(t)
	c := newClient(t)
	c.attach(g)
	c.read(len(banner))
	c.cut(g)
	g.ticks(12*60 - 1)
	c.attach(g)
	c.echo("kept 11:59")
	c.cut(g)
	g.ticks(12 * 60)
	c.refused(g)
}

func TestPausedGapNotCounted(t *testing.T) {
	g := newRig(t)
	c := newClient(t)
	c.attach(g)
	c.read(len(banner))
	c.cut(g)
	g.ticks(10 * 60)
	g.clk.Advance(48 * time.Hour)
	g.ticks(60)
	c.attach(g)
	c.echo("kept through a pause")
}

func TestBannerFirstThenUnknownSessionAnswered(t *testing.T) {
	g := newRig(t)
	signer := newSigner(t)
	id := resume.NewID()
	proof, err := resume.Prove(signer, id, 1, "box-1")
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	go g.r.handle(b)
	readBanner(t, a)
	payload := append(append(append(resume.Magic[:], resume.Version), id[:]...), proof...)
	if err := resume.WriteFrame(a, resume.Frame{Type: resume.TypeResume, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	f, err := resume.ReadFrame(a)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != resume.TypeClose || string(f.Payload) != "session unknown" {
		t.Fatalf("answer %+v", f)
	}
}

func TestAttachStartsServeWhenNoneAnswers(t *testing.T) {
	dir, err := os.MkdirTemp("", "sr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	r := New(Config{Target: fakeSSHD(t), Clock: &fakeClock{}})
	start := func() error {
		ln, err := net.Listen("unix", socket)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() { _ = r.Serve(ln) }()
		return nil
	}
	c := newClient(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	exited := make(chan error, 1)
	go func() { exited <- Attach(socket, inR, outW, start) }()
	readBanner(t, outR)
	go func() { _ = c.s.Attach(pipeConn{outR, inW}) }()
	if got := string(c.read(len(banner))); got != banner {
		t.Fatalf("banner %q", got)
	}
	_ = inW.Close()
	if err := <-exited; err != nil {
		t.Fatalf("attach: %v", err)
	}
}

type pipeConn struct {
	*io.PipeReader
	*io.PipeWriter
}

func (p pipeConn) Close() error {
	_ = p.PipeReader.Close()
	_ = p.PipeWriter.Close()
	return nil
}
