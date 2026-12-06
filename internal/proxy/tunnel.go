package proxy

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

// tunnel is one CONNECT's connection. A refused tunnel is reported by the first request read in it, with that
// request's method and path, or else once when it closes: a client that rejects the proxy's certificate sends none.
// Its client has wait to send that request, since TLS waits for the client to speak first and it may never.
type tunnel struct {
	mu      sync.Mutex
	pending func()
	wait    time.Duration
	held    net.Conn
}

type tunnelKey struct{}

// handshakeTimeout is how long a TLS handshake may take, either side of the proxy.
const handshakeTimeout = 10 * time.Second

// ServeHTTP serves a request to the proxy, a CONNECT through a connection whose close its tunnel hears.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, ok := w.(http.Hijacker); ok && r.Method == http.MethodConnect {
		t := &tunnel{wait: cmp.Or(p.cfg.Handshake, handshakeTimeout)}
		w, r = tunnelWriter{ResponseWriter: w, hijacker: h, t: t}, r.WithContext(context.WithValue(r.Context(), tunnelKey{}, t))
	}
	p.gp.ServeHTTP(w, r)
}

func tunnelOf(ctx context.Context) *tunnel {
	t, _ := ctx.Value(tunnelKey{}).(*tunnel)
	return t
}

// refused holds report until the tunnel either carries a request or closes.
func (t *tunnel) refused(report func()) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending = report
}

// requested drops the held report, since the request read in the tunnel reports itself, and lifts the deadline.
func (t *tunnel) requested() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending = nil
	if t.held != nil {
		_ = t.held.SetDeadline(time.Time{})
		t.held = nil
	}
}

// hold is true for a refused tunnel, whose connection then closes at its deadline unless a request lifts it.
func (t *tunnel) hold(c net.Conn) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == nil {
		return false
	}
	t.held = c
	_ = c.SetDeadline(time.Now().Add(t.wait))
	return true
}

func (t *tunnel) closed() {
	t.mu.Lock()
	report := t.pending
	t.pending = nil
	t.mu.Unlock()
	if report != nil {
		go report()
	}
}

// tunnelWriter hands the proxy the hijacked connection, which for a refused tunnel tells the tunnel when it closes.
// Any other tunnel gets the connection as it is, so a sibling's half-close reaches it.
type tunnelWriter struct {
	http.ResponseWriter
	hijacker http.Hijacker
	t        *tunnel
}

func (w tunnelWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := w.hijacker.Hijack()
	if err != nil {
		return nil, nil, fmt.Errorf("hijack tunnel: %w", err)
	}
	if !w.t.hold(c) {
		return c, rw, nil
	}
	return &tunnelConn{Conn: c, t: w.t}, rw, nil
}

type tunnelConn struct {
	net.Conn
	t    *tunnel
	once sync.Once
}

func (c *tunnelConn) Close() error {
	c.once.Do(c.t.closed)
	return c.Conn.Close() //nolint:wrapcheck // the connection's own error, as an unwrapped conn gives it
}
