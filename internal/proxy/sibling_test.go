package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

var innerMain = netip.MustParseAddr("10.251.77.10")

// siblingsOf has the proxy treat the inner Box range as the task's Boxes, and resolve names from names.
func siblingsOf(names map[string][]string) func(*proxy.Config) {
	return func(c *proxy.Config) {
		c.Siblings = proxy.SiblingAddrs(innerMain)
		c.Lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, a := range names[host] {
				out = append(out, netip.MustParseAddr(a))
			}
			if out == nil {
				return nil, errors.New("no such host")
			}
			return out, nil
		}
	}
}

func TestSiblingAddrsAreTheMainBoxAndTheNextOnesUpToTheLimit(t *testing.T) {
	got := proxy.SiblingAddrs(innerMain)
	want := []netip.Addr{
		netip.MustParseAddr("10.251.77.10"), netip.MustParseAddr("10.251.77.11"),
		netip.MustParseAddr("10.251.77.12"), netip.MustParseAddr("10.251.77.13"),
	}
	if !slices.Equal(got, want) || len(got) != domain.MaxBoxes {
		t.Errorf("SiblingAddrs = %v, want %v", got, want)
	}
	if proxy.SiblingAddrs(netip.Addr{}) != nil {
		t.Error("an unset Box address gave siblings")
	}
}

func TestAHostThatNamesASiblingBoxPassesWithNoRuleAndNoCredential(t *testing.T) {
	g := newRig(t, policy(1), siblingsOf(map[string][]string{"api": {"10.251.77.11"}}))
	proxy.ForgeAt(g.p, hostPort(g.plain))
	port := strings.Split(hostPort(g.plain), ":")[1]
	resp, body := do(t, g.client, "GET", "http://api:"+port+"/", http.Header{"Authorization": {"Bearer from-the-box"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", resp.Status, body)
	}
	if strings.Contains(body, value) || len(g.portal.askedFor()) != 0 {
		t.Errorf("a credential was read or set for a sibling: asked %v, headers %s", g.portal.askedFor(), body)
	}
	if strings.Contains(body, "Proxy-Authorization") {
		t.Errorf("the proxy's password reached the sibling: %s", body)
	}
	if n := len(g.portal.reports()); n != 0 {
		t.Errorf("%d refused requests were reported for a sibling", n)
	}
}

func TestAHostThatDoesNotResolveIntoTheBoxRangeIsJudgedByThePolicy(t *testing.T) {
	g := newRig(t, policy(1), siblingsOf(map[string][]string{
		"outside": {"10.251.77.20"},
		"mixed":   {"10.251.77.11", "10.251.77.20"},
		"public":  {"203.0.113.9"},
	}))
	proxy.ForgeAt(g.p, hostPort(g.plain))
	port := strings.Split(hostPort(g.plain), ":")[1]
	for _, host := range []string{"outside", "mixed", "public", "unknown"} {
		resp, body := do(t, g.client, "GET", "http://"+host+":"+port+"/", nil)
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "host_not_allowed" {
			t.Errorf("%s: %s with reason %q: %s", host, resp.Status, resp.Header.Get("X-Deny-Reason"), body)
		}
	}
}

func TestOnlyASingleLabelNameIsAHostOfASibling(t *testing.T) {
	in := []string{"10.251.77.11"}
	g := newRig(t, policy(1), siblingsOf(map[string][]string{"api.example.org": in, "10.251.77.11": in, "a.b": in}))
	proxy.ForgeAt(g.p, hostPort(g.plain))
	port := strings.Split(hostPort(g.plain), ":")[1]
	for _, host := range []string{"api.example.org", "10.251.77.11", "a.b"} {
		if resp, _ := do(t, g.client, "GET", "http://"+host+":"+port+"/", nil); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s passed as a sibling: %s", host, resp.Status)
		}
	}
}

func TestAProxyWithNoSiblingsPassesNoName(t *testing.T) {
	g := newRig(t, policy(1))
	proxy.ForgeAt(g.p, hostPort(g.plain))
	port := strings.Split(hostPort(g.plain), ":")[1]
	if resp, _ := do(t, g.client, "GET", "http://api:"+port+"/", nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("api passed with no siblings configured: %s", resp.Status)
	}
}

func TestASiblingStillNeedsTheProxysPassword(t *testing.T) {
	g := newRig(t, policy(1), siblingsOf(map[string][]string{"api": {"10.251.77.11"}}))
	proxy.ForgeAt(g.p, hostPort(g.plain))
	port := strings.Split(hostPort(g.plain), ":")[1]
	u, _ := url.Parse(g.proxy)
	u.User = nil
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u)}}
	if resp, _ := do(t, c, "GET", "http://api:"+port+"/", nil); resp.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("a request with no password got %s", resp.Status)
	}
}

func TestAnHTTPSTunnelToASiblingIsOpenedUntouched(t *testing.T) {
	g := newRig(t, policy(1), siblingsOf(map[string][]string{"api": {"10.251.77.11"}}))
	proxy.ForgeAt(g.p, hostPort(g.tlsUp))
	port := strings.Split(hostPort(g.tlsUp), ":")[1]
	trust := x509.NewCertPool()
	trust.AddCert(g.tlsUp.Certificate())
	u, _ := url.Parse(g.proxy)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{RootCAs: trust, ServerName: "example.com"}}}
	if resp, body := do(t, c, "GET", "https://api:"+port+"/", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("https to a sibling: %s: %s", resp.Status, body)
	}
}

func TestASiblingNameIsLookedUpWithinAShortTime(t *testing.T) {
	slow := func(c *proxy.Config) {
		c.Siblings = proxy.SiblingAddrs(innerMain)
		c.Lookup = func(ctx context.Context, _ string) ([]netip.Addr, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	g := newRig(t, wire.Policy{}, slow)
	start := time.Now()
	resp, _ := do(t, g.client, "GET", "http://api:3000/", nil)
	if resp.StatusCode != http.StatusForbidden || time.Since(start) > 4*time.Second {
		t.Errorf("a name that never resolves: %s after %v", resp.Status, time.Since(start))
	}
}
