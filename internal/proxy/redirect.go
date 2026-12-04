package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// ServeRedirectedTLS serves the TLS connections the Box redirects from its nested containers, which name no
// proxy and hold no password, until ln closes. Each is judged as a CONNECT to its server name at port, the port
// the redirect took it from, and intercepted like any other. Only from, the Box's address, may connect.
func (p *Proxy) ServeRedirectedTLS(ln net.Listener, from netip.Addr, port int) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return fmt.Errorf("redirected tls: %w", err)
		}
		go p.redirectedTLS(c, from, port)
	}
}

func (p *Proxy) redirectedTLS(c net.Conn, from netip.Addr, port int) {
	if !sentFrom(c.RemoteAddr().String(), from) {
		_ = c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	name, hello, err := serverName(c)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		p.cfg.Log.Debug("redirected tls", "err", err)
		_ = c.Close()
		return
	}
	target := net.JoinHostPort(name, strconv.Itoa(port))
	r := &http.Request{
		Method: http.MethodConnect, URL: &url.URL{Host: target}, Host: target, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Proxy-Authorization": {p.basic()}}, RemoteAddr: c.RemoteAddr().String(),
	}
	r = r.WithContext(context.WithValue(context.Background(), containerKey{}, true))
	p.gp.ServeHTTP(&redirected{conn: &replayed{Conn: c, r: io.MultiReader(bytes.NewReader(hello), c)}}, r)
}

// RedirectedHTTP serves the plain HTTP requests the Box redirects from its nested containers, each judged as a
// proxy request to its Host. Only from, the Box's address, may send them.
func (p *Proxy) RedirectedHTTP(from netip.Addr) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sentFrom(r.RemoteAddr, from) {
			http.Error(w, "the proxy takes redirected requests from the Box only\n", http.StatusForbidden)
			return
		}
		r.URL.Scheme, r.URL.Host = "http", r.Host
		r.Header.Set("Proxy-Authorization", p.basic())
		p.gp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), containerKey{}, true)))
	})
}

// containerKey marks a request the Box redirected from a nested container: it is judged like any other, but never
// gets a credential or the task token.
type containerKey struct{}

func fromContainer(ctx context.Context) bool { return ctx.Value(containerKey{}) != nil }

func (p *Proxy) basic() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x:"+p.cfg.Pass))
}

// sentFrom is true for a connection from any Box of the task: from is the main Box's address, and the others follow it.
func sentFrom(remote string, from netip.Addr) bool {
	ap, err := netip.ParseAddrPort(remote)
	return err == nil && slices.Contains(SiblingAddrs(from), ap.Addr().Unmap())
}

var errHelloRead = errors.New("client hello read")

// serverName reads the client's TLS hello for its server name, and returns the bytes it read so they can be
// replayed to whoever handles the connection.
func serverName(c net.Conn) (string, []byte, error) {
	var seen bytes.Buffer
	name := ""
	err := tls.Server(helloOnly{r: io.TeeReader(c, &seen)}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			name = h.ServerName
			return nil, errHelloRead
		},
	}).Handshake()
	if name == "" {
		return "", nil, errors.Join(errors.New("a redirected TLS connection names no server"), err)
	}
	return name, seen.Bytes(), nil
}

// helloOnly is a connection the TLS server can only read the hello from.
type helloOnly struct {
	net.Conn
	r io.Reader
}

func (h helloOnly) Read(b []byte) (int, error)     { return h.r.Read(b) } //nolint:wrapcheck // a reader's io.EOF must pass as it is
func (helloOnly) Write([]byte) (int, error)        { return 0, io.ErrClosedPipe }
func (helloOnly) SetDeadline(time.Time) error      { return nil }
func (helloOnly) SetReadDeadline(time.Time) error  { return nil }
func (helloOnly) SetWriteDeadline(time.Time) error { return nil }

// accessDenied is the fatal access_denied alert record: HTTP bytes in a TLS stream read as "wrong version number".
var accessDenied = []byte{21, 3, 3, 0, 2, 2, 49}

// replayed replays the hello before the rest of the connection, and drops the proxy's answer to the CONNECT
// the client never sent: a 200 is dropped, and any other answer is a refusal, sent as an alert instead.
type replayed struct {
	net.Conn
	r       io.Reader
	started bool
	refused bool
}

func (c *replayed) Read(b []byte) (int, error) { return c.r.Read(b) } //nolint:wrapcheck // a reader's io.EOF must pass as it is

func (c *replayed) Write(b []byte) (int, error) {
	if c.refused {
		return len(b), nil
	}
	if !c.started {
		c.started = true
		if bytes.HasPrefix(b, []byte("HTTP/1.1 200 ")) {
			return len(b), nil
		}
		c.refused = true
		if _, err := c.Conn.Write(accessDenied); err != nil {
			return 0, err //nolint:wrapcheck // the connection's own error, as an unwrapped conn gives it
		}
		return len(b), nil
	}
	return c.Conn.Write(b) //nolint:wrapcheck // the connection's own error, as an unwrapped conn gives it
}

// redirected hands the connection to the proxy as a hijacked CONNECT.
type redirected struct{ conn *replayed }

func (w *redirected) Header() http.Header         { return http.Header{} }
func (w *redirected) Write(b []byte) (int, error) { return w.conn.Write(b) }
func (w *redirected) WriteHeader(int)             {}
func (w *redirected) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}
