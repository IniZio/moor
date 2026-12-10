package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

type connKey struct{}

// newOneAtATime starts an HTTP/2 upstream that answers one stream of a connection at a time: the first sends half its
// body and waits for release, and every other stream of that connection waits for it to finish.
func newOneAtATime(t *testing.T, release <-chan struct{}) *httptest.Server {
	t.Helper()
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn := r.Context().Value(connKey{}).(*sync.Mutex)
		turn.Lock()
		defer turn.Unlock()
		_, _ = io.WriteString(w, "half")
		_ = http.NewResponseController(w).Flush()
		if r.URL.Path == "/large" {
			<-release
		}
		_, _ = io.WriteString(w, "half")
	}))
	up.EnableHTTP2 = true
	up.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, connKey{}, &sync.Mutex{})
	}
	up.StartTLS()
	t.Cleanup(up.Close)
	return up
}

func TestARequestGetsItsHeadersWhileAnotherToTheSameHostStillDownloads(t *testing.T) {
	release := make(chan struct{})
	up := newOneAtATime(t, release)
	finish := sync.OnceFunc(func() { close(release) })
	t.Cleanup(finish)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) { c.Upstream = &tls.Config{RootCAs: roots} })
	host := hostPort(up)
	g.portal.set(policy(1, rule("registry", host, "GET /**")))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	large, err := g.client.Get("https://" + host + "/large")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = large.Body.Close() }()
	small, err := g.client.Get("https://" + host + "/small")
	if err != nil {
		t.Fatalf("the second request got no headers while the first downloads: %v", err)
	}
	_ = small.Body.Close()
	finish()
	if b, err := io.ReadAll(large.Body); err != nil || string(b) != "halfhalf" {
		t.Fatalf("the first download ended with %q, %v", b, err)
	}
}
