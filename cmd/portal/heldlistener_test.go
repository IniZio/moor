package main

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

// heldListener is a loopback listener whose socket outlives the replica serving on it. Closing it ends that server's
// accepts and leaves the socket bound, so connections made meanwhile queue until the next replica serves on it, as a
// deploy that hands the port over does. Binding a port, closing it and binding it again would race every parallel
// test's own binds and outgoing connections for that port.
type heldListener struct {
	tcp       *net.TCPListener
	mu        sync.Mutex
	serving   bool
	released  chan struct{}
	accepting sync.WaitGroup
}

// holdOn binds addr and holds the socket until the test ends.
func holdOn(t *testing.T, addr string) *heldListener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	h := &heldListener{tcp: ln.(*net.TCPListener)}
	t.Cleanup(func() { _ = h.tcp.Close() })
	return h
}

// serveOn hands the socket to a new server: its accepts work until its Close.
func (h *heldListener) serveOn() *heldListener {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.tcp.SetDeadline(time.Time{})
	h.serving, h.released = true, make(chan struct{})
	return h
}

// Released is closed once the server serving now has closed the listener and none of its accepts is left, so the next
// server may take the socket with serveOn.
func (h *heldListener) Released() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.released
}

func (h *heldListener) Accept() (net.Conn, error) {
	h.mu.Lock()
	if !h.serving {
		h.mu.Unlock()
		return nil, net.ErrClosed
	}
	h.accepting.Add(1)
	h.mu.Unlock()
	defer h.accepting.Done()
	c, err := h.tcp.Accept()
	if err != nil {
		return nil, fmt.Errorf("accept: %w", err)
	}
	return c, nil
}

// Close ends the serving server's accepts, waits until none is in flight, and keeps the socket bound.
func (h *heldListener) Close() error {
	h.mu.Lock()
	was := h.serving
	h.serving = false
	h.mu.Unlock()
	if !was {
		return nil
	}
	_ = h.tcp.SetDeadline(time.Now())
	h.accepting.Wait()
	close(h.released)
	return nil
}

func (h *heldListener) Addr() net.Addr { return h.tcp.Addr() }
