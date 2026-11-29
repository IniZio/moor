package proxy_test

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
)

var loopback = netip.MustParseAddr("127.0.0.1")

// redirectedTLS starts the redirected TLS listener, taking connections from from as if redirected from port.
func redirectedTLS(t *testing.T, g *rig, from netip.Addr, port int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = g.p.ServeRedirectedTLS(ln, from, port) }()
	return ln.Addr().String()
}

func upstreamPort(t *testing.T, s *httptest.Server) int {
	t.Helper()
	port, err := strconv.Atoi(strings.Split(hostPort(s), ":")[1])
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestARedirectedTLSConnectionToAnAnyRuleHostIsTunnelledUntouched(t *testing.T) {
	g := newRig(t, policy(1))
	port := upstreamPort(t, g.tlsUp)
	g.portal.set(policy(2, rule("db", "localhost:"+strconv.Itoa(port), "*")))
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	c, err := tls.Dial("tcp", redirectedTLS(t, g, loopback, port), &tls.Config{ServerName: "localhost", InsecureSkipVerify: true}) //nolint:gosec // the test compares the certificate itself
	if err != nil {
		t.Fatalf("a redirected connection to an allowed host: %v", err)
	}
	defer func() { _ = c.Close() }()
	if !c.ConnectionState().PeerCertificates[0].Equal(g.tlsUp.Certificate()) {
		t.Fatal("the redirected connection did not reach the upstream with its own certificate")
	}
}

func TestARedirectedTLSConnectionToAnUnlistedHostIsRefusedAndReported(t *testing.T) {
	g := newRig(t, policy(1))
	if c, err := tls.Dial("tcp", redirectedTLS(t, g, loopback, 443), &tls.Config{ServerName: "unlisted.test"}); err == nil {
		_ = c.Close()
		t.Fatal("a redirected connection to an unlisted host completed its handshake")
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Host != "unlisted.test" || r.Port != 443 || r.Method != "CONNECT" || r.Reason != "host_not_allowed" {
		t.Fatalf("report %+v", r)
	}
}

func TestARedirectedRequestIsJudgedByItsHostAndOnlyFromTheBox(t *testing.T) {
	g := newRig(t, policy(1))
	host := localhost(g.plain)
	g.portal.set(policy(2, rule("web", host, "GET /hello")))
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	for _, c := range []struct {
		from netip.Addr
		path string
		want int
	}{
		{loopback, "/hello", http.StatusOK},
		{loopback, "/other", http.StatusForbidden},
		{netip.MustParseAddr("127.0.0.2"), "/hello", http.StatusForbidden},
	} {
		srv := httptest.NewServer(g.p.RedirectedHTTP(c.from))
		req, err := http.NewRequest(http.MethodGet, srv.URL+c.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("GET %s from %s answered %d, want %d", c.path, c.from, resp.StatusCode, c.want)
		}
	}
}
