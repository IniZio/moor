package proxy

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
)

// tunnel is one CONNECT's connection. A refused tunnel is reported by the first request read in it, with that
// request's method and path, or else once when it closes: a client that rejects the proxy's certificate sends none.
type tunnel struct {
	mu      sync.Mutex
	pending func()
}

type tunnelKey struct{}

// ServeHTTP serves a request to the proxy, a CONNECT through a connection whose close its tunnel hears.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, ok := w.(http.Hijacker); ok && r.Method == http.MethodConnect {
		t := &tunnel{}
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

// requested drops the held report, since the request read in the tunnel reports itself.
func (t *tunnel) requested() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending = nil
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

// tunnelWriter hands the proxy a hijacked connection that tells its tunnel when it closes.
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
