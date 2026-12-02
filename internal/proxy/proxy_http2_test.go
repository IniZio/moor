package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

func newHTTP2Client(g *rig) *http.Client {
	tr := g.client.Transport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = true
	tr.TLSClientConfig.NextProtos = []string{"h2"}
	return &http.Client{Timeout: 5 * time.Second, Transport: tr}
}

func TestAnHTTP2RequestTheRuleDoesNotAllowIsRefusedAsOverHTTP1AndNeverReachesTheUpstream(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		echo(w, r)
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) { c.Upstream = &tls.Config{RootCAs: roots} })
	host := hostPort(up)
	g.portal.set(policy(1, withCred(rule("model", host, "POST /**"), "model", wire.Inject{Header: "Authorization", Form: "Bearer {secret}"})))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	h1, h1Body := do(t, g.client, "GET", "https://"+host+"/x", nil)
	h2, h2Body := do(t, newHTTP2Client(g), "GET", "https://"+host+"/x", nil)
	if h2.ProtoMajor != 2 {
		t.Fatalf("the client spoke %s, not HTTP/2", h2.Proto)
	}
	if h2.StatusCode != http.StatusForbidden || h2.StatusCode != h1.StatusCode || h2.Header.Get("X-Deny-Reason") != "request_not_allowed" || h2.Header.Get("X-Deny-Reason") != h1.Header.Get("X-Deny-Reason") {
		t.Fatalf("HTTP/2 got %s with reason %q, HTTP/1.1 got %s with reason %q", h2.Status, h2.Header.Get("X-Deny-Reason"), h1.Status, h1.Header.Get("X-Deny-Reason"))
	}
	if h2Body != h1Body {
		t.Errorf("the refusal bodies differ: %q vs %q", h2Body, h1Body)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the upstream saw %d refused requests", n)
	}
}

func TestAnHTTP2RequestToAHostWithNoRuleIsRefused(t *testing.T) {
	g := newRig(t, wire.Policy{})
	g.portal.set(policy(1, rule("other", "other.example:443", "GET /**")))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	u := "https://" + hostPort(g.tlsUp) + "/x"
	for name, c := range map[string]*http.Client{"HTTP/1.1": g.client, "HTTP/2": newHTTP2Client(g)} {
		resp, err := c.Get(u)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("%s: the host with no rule answered %s", name, resp.Status)
		}
		if !strings.Contains(err.Error(), "Forbidden") {
			t.Errorf("%s: the tunnel was not refused with 403: %v", name, err)
		}
	}
}
