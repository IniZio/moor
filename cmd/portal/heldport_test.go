package main

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

// heldPort is a socket the test keeps open across replica restarts. A port closed between two replicas is free, and
// another test's listener or outgoing connection can take it before the restart listens again.
type heldPort struct{ ln *net.TCPListener }

func holdPort(t *testing.T, addr string) *heldPort {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return &heldPort{ln: ln.(*net.TCPListener)}
}

// lease lends the socket to one replica. The old lease must be closed before the next one accepts, as a restart does.
func (p *heldPort) lease() *portLease {
	return &portLease{ln: p.ln, done: make(chan struct{}), gone: make(chan struct{})}
}

// portLease leaves the socket open on Close, then answers net.ErrClosed, since http.Server retries a deadline error.
type portLease struct {
	ln         *net.TCPListener
	accepting  sync.Mutex
	once       sync.Once
	done, gone chan struct{}
}

func (l *portLease) Accept() (net.Conn, error) {
	l.accepting.Lock()
	defer l.accepting.Unlock()
	if l.isClosed() {
		return nil, net.ErrClosed
	}
	c, err := l.ln.Accept()
	switch {
	case !l.isClosed() && err != nil:
		return nil, fmt.Errorf("accept: %w", err)
	case !l.isClosed():
		return c, nil
	}
	if c != nil {
		_ = c.Close()
	}
	return nil, net.ErrClosed
}

func (l *portLease) isClosed() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// Close breaks the Accept in flight with a past deadline and waits for it, so the next lease accepts with none.
func (l *portLease) Close() error {
	l.once.Do(func() {
		close(l.done)
		_ = l.ln.SetDeadline(time.Now())
		l.accepting.Lock()
		_ = l.ln.SetDeadline(time.Time{})
		l.accepting.Unlock()
		close(l.gone)
	})
	return nil
}

func (l *portLease) Addr() net.Addr { return l.ln.Addr() }
