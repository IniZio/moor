package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// fakeScreens hands out screens that echo what a viewer sends, each kept with its Box and mode. fakeHost.failScreen, when
// set, is why each one fails to open.
type fakeScreens struct {
	mu  sync.Mutex
	all []*fakeScreen
}

func (s *fakeScreens) get(i int) *fakeScreen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all[i]
}

func (s *fakeScreens) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.all)
}

type fakeScreen struct {
	box    domain.BoxName
	steer  bool
	out    chan []byte
	closed chan struct{}
	once   sync.Once
}

func (h *fakeHost) Screen(_ context.Context, _ string, box domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	if h.failScreen != "" {
		return nil, errors.New(h.failScreen)
	}
	s := &fakeScreen{box: box, steer: steer, out: make(chan []byte, 16), closed: make(chan struct{})}
	h.screens.mu.Lock()
	defer h.screens.mu.Unlock()
	h.screens.all = append(h.screens.all, s)
	return s, nil
}

func (s *fakeScreen) Read(p []byte) (int, error) {
	select {
	case b := <-s.out:
		return copy(p, b), nil
	case <-s.closed:
		return 0, io.EOF
	}
}

func (s *fakeScreen) Write(p []byte) (int, error) {
	select {
	case s.out <- append([]byte("echo:"), p...):
		return len(p), nil
	case <-s.closed:
		return 0, io.ErrClosedPipe
	}
}

func (s *fakeScreen) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func endsSoon(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not end", what)
	}
}

func TestABoxScreenCarriesRawBytesBothWaysAndClosingItsStreamEndsTheViewer(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	st, err := s.Open(g.ctx, wire.KindBoxScreen, wire.BoxScreen{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}, Steer: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	screen := g.host.screens.get(0)
	if screen.box != domain.MainBox || !screen.steer {
		t.Fatalf("the screen opened on Box %q steering %v, want the main Box steering", screen.box, screen.steer)
	}
	if _, err := st.Write([]byte("RFB 003.008\n")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len("echo:RFB 003.008\n"))
	if _, err := io.ReadFull(st, got); err != nil || string(got) != "echo:RFB 003.008\n" {
		t.Fatalf("the viewer read %q, %v: want the screen's raw bytes, no frames", got, err)
	}
	_ = st.Close()
	endsSoon(t, screen.closed, "the screen of a closed stream")
}

func TestABoxScreenThatEndsInTheBoxEndsItsStream(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatal(err)
	}
	st, err := s.Open(g.ctx, wire.KindBoxScreen, wire.BoxScreen{Fence: start.Fence, Name: "api"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	screen := g.host.screens.get(0)
	if screen.box != "api" || screen.steer {
		t.Fatalf("the screen opened on Box %q steering %v, want Box api watched", screen.box, screen.steer)
	}
	_ = screen.Close()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, st)
		close(done)
	}()
	endsSoon(t, done, "the stream of a screen that ended")
}

func TestABoxScreenOfAStoppedOrUnknownBoxOrOfAnotherLaunchIsRefused(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: "api"}, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"api": "Box api is stopped", "web": "no Box web"} {
		err := call(g.ctx, s, wire.KindBoxScreen, wire.BoxScreen{Fence: start.Fence, Name: name}, nil)
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeRefused || !strings.Contains(we.Msg, want) {
			t.Errorf("a screen of Box %s answered %v, want refused saying %q", name, err, want)
		}
	}
	other := start.Fence
	other.Run++
	if err := call(g.ctx, s, wire.KindBoxScreen, wire.BoxScreen{Fence: other, Name: "api"}, nil); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Errorf("a screen of another launch: %v", err)
	}
	if n := g.host.screens.count(); n != 0 {
		t.Errorf("the refused screens opened %d in the Box", n)
	}
}

func TestABoxScreenTheBoxCannotShowFailsWithItsReason(t *testing.T) {
	g := newRig(t)
	g.host.failScreen = "XOpenDisplay(\":0\") failed."
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	err := call(g.ctx, s, wire.KindBoxScreen, wire.BoxScreen{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}}, nil)
	if err == nil || !strings.Contains(err.Error(), g.host.failScreen) {
		t.Errorf("a screen with no display answered %v, want the reason %q", err, g.host.failScreen)
	}
}

func TestTheRunnerSpeaksTheScreenProtocol(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Proto < wire.ProtoBoxScreen {
		t.Fatalf("status %+v, %v, want a protocol that serves box.screen", st, err)
	}
}
