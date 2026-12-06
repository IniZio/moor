package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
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

func TestARedirectedTLSConnectionIsDecryptedAndNeverGetsTheCredential(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.Upstream.ServerName = "example.com" })
	port := upstreamPort(t, g.tlsUp)
	host := "localhost:" + strconv.Itoa(port)
	g.portal.set(policy(2, withCred(rule("db", host, "GET /**"), "db", wire.Inject{Header: "Authorization", Form: "Bearer {secret}"})))
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	c, err := tls.Dial("tcp", redirectedTLS(t, g, loopback, port), &tls.Config{ServerName: "localhost", InsecureSkipVerify: true}) //nolint:gosec // the test compares the certificate itself
	if err != nil {
		t.Fatalf("a redirected connection to an allowed host: %v", err)
	}
	defer func() { _ = c.Close() }()
	if c.ConnectionState().PeerCertificates[0].Equal(g.tlsUp.Certificate()) {
		t.Fatal("the redirected connection reached the upstream's own certificate, so the proxy did not decrypt")
	}
	req, err := http.NewRequest(http.MethodGet, "https://"+host+"/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Write(c); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var seen http.Header
	_ = json.Unmarshal(body, &seen)
	if resp.StatusCode != http.StatusOK || seen.Get("Authorization") != "" {
		t.Fatalf("a container's request answered %s and reached the upstream with an Authorization of %d bytes, want none", resp.Status, len(seen.Get("Authorization")))
	}
	if r := g.portal.askedFor(); len(r) != 0 {
		t.Fatalf("the proxy read the credential for a container: %v", r)
	}
	shell, shellBody := do(t, g.client, http.MethodGet, "https://"+host+"/x", nil)
	_ = json.Unmarshal([]byte(shellBody), &seen)
	if shell.StatusCode != http.StatusOK || seen.Get("Authorization") != "Bearer "+value {
		t.Fatalf("the agent shell's request answered %s without the credential", shell.Status)
	}
}

func TestARedirectedRequestToThePortalNeverGetsTheTaskToken(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.TaskToken = taskToken })
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	srv := httptest.NewServer(g.p.RedirectedHTTP(loopback))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/tasks/7/results", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = hostPort(g.home)
	req.Header.Set("Authorization", "Bearer moor-placeholder-task")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	g.portal.mu.Lock()
	defer g.portal.mu.Unlock()
	if got := g.portal.calls["/internal/tasks/7/results"]; resp.StatusCode != http.StatusCreated || got != "Bearer moor-placeholder-task" {
		t.Fatalf("a container's call to its task's results answered %s and reached the portal with %q, want the placeholder", resp.Status, got)
	}
}

func TestARedirectedTLSRequestToAnUnlistedHostGetsTheFourLinesAndIsReported(t *testing.T) {
	g := newRig(t, policy(1))
	trust := g.client.Transport.(*http.Transport).TLSClientConfig.RootCAs
	addr := redirectedTLS(t, g, loopback, 443)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{RootCAs: trust},
	}}
	resp, body := do(t, c, "GET", "https://unlisted.test/page", nil)
	want := "moor refused GET https://unlisted.test/page\n" +
		"host unlisted.test: no task, repository or org rule allows GET /page on it\n" +
		"Narrowest line: task spec permissions.hosts: [unlisted.test]\n" + proposeOwn
	if resp.StatusCode != http.StatusForbidden || body != want {
		t.Fatalf("a redirected request to an unlisted host: %s:\n%s\nwant the four lines:\n%s", resp.Status, body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Host != "unlisted.test" || r.Port != 443 || r.Method != "GET" || r.Path != "/page" || r.Reason != "host_not_allowed" {
		t.Fatalf("report %+v", r)
	}
}

type recorded struct {
	net.Conn
	got bytes.Buffer
}

func (c *recorded) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.got.Write(b[:n])
	return n, err //nolint:wrapcheck // a reader's io.EOF must pass as it is
}

func TestARedirectedTLSConnectionTheProxyCannotJudgeIsATLSAlertNotHTTPBytes(t *testing.T) {
	g := newRig(t, policy(1))
	g.portal.mu.Lock()
	g.portal.ended = true
	g.portal.mu.Unlock()
	waitFor(t, "the policy dropped", func() bool { return g.p.Refresh(context.Background()) != nil })
	raw, err := net.Dial("tcp", redirectedTLS(t, g, loopback, 443))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	rec := &recorded{Conn: raw}
	err = tls.Client(rec, &tls.Config{ServerName: "unlisted.test"}).Handshake()
	if err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("the client's handshake error %v, want the access_denied alert", err)
	}
	_, _ = io.Copy(io.Discard, rec)
	if want := []byte{21, 3, 3, 0, 2, 2, 49}; !bytes.Equal(rec.got.Bytes(), want) {
		t.Fatalf("the client was sent % x, want the one fatal access_denied alert record % x", rec.got.Bytes(), want)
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
		{netip.MustParseAddr("126.255.255.254"), "/hello", http.StatusOK},
		{netip.MustParseAddr("126.255.255.253"), "/hello", http.StatusForbidden},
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
