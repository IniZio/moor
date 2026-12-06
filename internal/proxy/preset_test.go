package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var presetRepo = domain.NewReadSet(domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, nil, nil)

func presetPolicy(s domain.Settings) *domain.Policy {
	p := s.PolicyFor(domain.BoxProxy, 1, domain.Rule{}, presetRepo, []string{"npm-token/value", "github/value"}).WithPreset()
	return &p
}

func hostOn(host string, port int, allow ...string) domain.Rule {
	r := domain.Rule{Name: "own", Hosts: []domain.HostPort{{Host: domain.HostPattern(host), Port: port}}}
	for _, a := range allow {
		r.Allow.Entries = append(r.Allow.Entries, domain.Entry{Methods: []domain.Method{"GET"}, Path: a})
	}
	return r
}

func TestAnEmptyRulesSectionPassesEveryRequestToAPresetHost(t *testing.T) {
	pol := presetPolicy(domain.Settings{})
	for _, c := range []struct {
		host   string
		port   int
		method domain.Method
	}{
		{"registry.npmjs.org", 443, "GET"},
		{"registry.npmjs.org", 443, "POST"},
		{"files.pythonhosted.org", 443, "HEAD"},
		{"registry-1.docker.io", 443, "PUT"},
		{"docker-images-prod.s3.dualstack.us-east-1.amazonaws.com", 443, "GET"},
		{"deb.debian.org", 80, "GET"},
		{"o1.c.lencr.org", 80, "GET"},
	} {
		if v := decide(pol, c.host, c.port, c.method, "/x"); v.pass == nil {
			t.Errorf("%s %s:%d was refused as %s", c.method, c.host, c.port, v.reason)
		}
	}
	if v := decide(pol, "github.com", 443, "GET", "/example-org/secret.git/info/refs"); v.pass != nil {
		t.Error("the toolchain group opened GitHub past its release downloads")
	}
}

// presetProxy is the proxy under the preset with every connection dialled to one TLS upstream, a client that trusts
// the proxy and one that trusts only the upstream, the paths the upstream saw, and the refusals the proxy reported.
type presetProxy struct {
	client   *http.Client
	stranger *http.Client
	up       *httptest.Server
	mu       sync.Mutex
	paths    []string
	blocked  []wire.BlockedReport
}

func newPresetProxy(t *testing.T, s domain.Settings) *presetProxy {
	t.Helper()
	g := &presetProxy{}
	g.up = httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.paths = append(g.paths, r.RequestURI)
	}))
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in wire.BlockedReport
		_ = json.NewDecoder(r.Body).Decode(&in)
		g.mu.Lock()
		defer g.mu.Unlock()
		g.blocked = append(g.blocked, in)
		w.WriteHeader(http.StatusNoContent)
	}))
	ca, caPEM, err := NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	upstream := x509.NewCertPool()
	upstream.AddCert(g.up.Certificate())
	p := New(Config{Portal: portal.URL, Task: "7", Token: "t", Pass: "pw", CA: ca, Upstream: &tls.Config{RootCAs: upstream, ServerName: "example.com"}})
	p.gp.Tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, g.up.Listener.Addr().String())
	}
	p.keepNewest(presetPolicy(s))
	srv := httptest.NewServer(p)
	t.Cleanup(func() { srv.Close(); portal.Close(); g.up.Close() })
	u, _ := url.Parse(srv.URL)
	u.User = url.UserPassword("x", "pw")
	trust := x509.NewCertPool()
	trust.AppendCertsFromPEM(caPEM)
	g.client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{RootCAs: trust}}}
	g.stranger = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{RootCAs: upstream, ServerName: "example.com"},
	}}
	return g
}

func (g *presetProxy) get(u string) (*http.Response, error) {
	resp, err := g.client.Get(u)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", u, err)
	}
	_ = resp.Body.Close()
	return resp, nil
}

func TestAPresetHostIsDecryptedSoOnlyAClientThatTrustsTheProxyReachesIt(t *testing.T) {
	g := newPresetProxy(t, domain.Settings{})
	resp, err := g.get("https://registry.npmjs.org/left-pad")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%v %+v: a client that trusts the proxy did not reach the preset host", err, resp)
	}
	if resp.TLS.PeerCertificates[0].Equal(g.up.Certificate()) {
		t.Fatal("the client saw the upstream's own certificate, so the proxy did not decrypt")
	}
	if resp, err := g.stranger.Get("https://registry.npmjs.org/left-pad"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a client that trusts only the upstream reached the preset host past the proxy")
	}
}

func TestAScopedPackagePathReachesAPresetHostUnchanged(t *testing.T) {
	g := newPresetProxy(t, domain.Settings{})
	if _, err := g.get("https://registry.npmjs.org/@types%2fnode"); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !slices.Equal(g.paths, []string{"/@types%2fnode"}) {
		t.Errorf("the upstream saw %q", g.paths)
	}
}

func TestATunnelOutsideThePresetIsRefusedAndListed(t *testing.T) {
	g := newPresetProxy(t, domain.Settings{})
	if resp, err := g.get("https://example.com/"); err != nil || resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != string(domain.DenyHost) {
		t.Fatalf("a host outside the preset answered %v %+v, want the proxy's 403", err, resp)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		got := slices.Clone(g.blocked)
		g.mu.Unlock()
		if len(got) == 1 && got[0].Host == "example.com" && got[0].Method == "GET" && got[0].Path == "/" && got[0].Reason == string(domain.DenyHost) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("refusals reported: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAHostOutsideThePresetIsStillRefused(t *testing.T) {
	pol := presetPolicy(domain.Settings{})
	for _, host := range []string{"example.com", "evil-registry.npmjs.org", "npmjs.org", "upload.pypi.org", "uploads.github.com", "s3.dualstack.us-east-1.amazonaws.com", "docker-images-prod.s3.dualstack.eu-west-1.amazonaws.com"} {
		if v := decide(pol, host, 443, "GET", "/x"); v.pass != nil || v.reason != domain.DenyHost {
			t.Errorf("%s: %+v", host, v)
		}
	}
}

func TestTheOffSwitchRefusesThePresetHostsAndAGroupListKeepsOnlyThose(t *testing.T) {
	off := presetPolicy(domain.Settings{PresetHosts: []domain.HostGroup{}})
	if v := decide(off, "registry.npmjs.org", 443, "GET", "/left-pad"); v.pass != nil || v.reason != domain.DenyHost {
		t.Errorf("with the preset off: %+v", v)
	}
	picked := presetPolicy(domain.Settings{PresetHosts: []domain.HostGroup{"pypi"}})
	if v := decide(picked, "pypi.org", 443, "GET", "/simple/"); v.pass == nil {
		t.Errorf("a picked group was refused: %+v", v)
	}
	if v := decide(picked, "registry.npmjs.org", 443, "GET", "/left-pad"); v.pass != nil || v.reason != domain.DenyHost {
		t.Errorf("a group left out: %+v", v)
	}
}

func TestARuleOfTheOrganisationBeatsThePresetOnTheSameHost(t *testing.T) {
	private := hostOn("registry.npmjs.org", 443, "/@example-org/**")
	private.Name, private.Credential = "npm-private", "npm-token"
	private.Inject = domain.HeaderInject{Name: "Authorization", Form: "Bearer {secret}"}
	private.Ask = []domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/@example-org/audit/**"}}
	pol := presetPolicy(domain.Settings{
		Rules: []domain.Rule{private},
	})
	if v := decide(pol, "registry.npmjs.org", 443, "GET", "/@example-org/ui"); v.pass == nil || v.pass.Name != "npm-private" || v.pass.Credential != "npm-token" {
		t.Errorf("a path of the rule: %+v", v)
	}
	if v := decide(pol, "registry.npmjs.org", 443, "GET", "/@example-org/audit/x"); v.reason != domain.DenyAsk || v.rule != "npm-private" {
		t.Errorf("an ask entry of the rule: %+v", v)
	}
	if v := decide(pol, "registry.npmjs.org", 443, "GET", "/left-pad"); v.pass == nil || v.pass.Credential != "" {
		t.Errorf("a public package must pass with no credential: %+v", v)
	}
}

func TestARuleThatAllowsEverythingOnAHostLeavesNoPresetRuleOnIt(t *testing.T) {
	everything := domain.AnyRequest("npm", "registry.npmjs.org", 443)
	pol := presetPolicy(domain.Settings{Rules: []domain.Rule{everything}})
	if got := covering(pol, "registry.npmjs.org", 443); len(got) != 1 || got[0].Name != "npm" {
		t.Errorf("rules on the host: %+v", got)
	}
	if got := covering(pol, "registry.yarnpkg.com", 443); len(got) != 1 || got[0].Name != "preset-npm" {
		t.Errorf("its sibling host keeps the preset: %+v", got)
	}
}

func TestOnlyTheBoxProxyAndTheWarmBuildGetThePreset(t *testing.T) {
	s := domain.Settings{}
	desk := s.PolicyFor(domain.DeskProxy, 1, domain.Rule{}, presetRepo, nil).WithPreset()
	if got := covering(&desk, "registry.npmjs.org", 443); len(got) != 0 {
		t.Errorf("the desk proxy got %+v", got)
	}
	build := s.BuildPolicyFor(1, presetRepo, nil).WithPreset()
	if v := decide(&build, "registry.npmjs.org", 443, "GET", "/left-pad"); v.pass == nil {
		t.Errorf("a warm build installs packages: %+v", v)
	}
}

func TestAnOrganisationGitRuleAndThePresetGiveExactlyTheOrganisationsReadsAndPushes(t *testing.T) {
	git := hostOn("github.com", 443)
	git.Name, git.Credential = "github-git", "github"
	git.Allow.Entries = []domain.Entry{{Methods: []domain.Method{"GET", "POST"}, Path: "/example-org/*.git/**"}}
	pol := presetPolicy(domain.Settings{
		Rules: []domain.Rule{git},
	})
	if got := covering(pol, "github.com", 443); len(got) != 1 || got[0].Name != "github-git" {
		t.Errorf("rules on github.com: %+v", got)
	}
	for _, path := range []string{"/example-org/shop-web.git/info/refs", "/example-org/shop-web.git/git-receive-pack"} {
		if v := decide(pol, "github.com", 443, "POST", path); v.pass == nil || v.pass.Name != "github-git" {
			t.Errorf("POST %s: %+v", path, v)
		}
	}
	for _, path := range []string{
		"/gradle/gradle-distributions/releases/download/v8.10.0/gradle-8.10-bin.zip",
		"/astral-sh/python-build-standalone/releases/download/20241016/cpython.tar.gz",
	} {
		if v := decide(pol, "github.com", 443, "GET", path); v.pass != nil {
			t.Errorf("GET %s passed as %s", path, v.pass.Name)
		}
	}
}
