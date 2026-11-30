package proxy

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var presetRepo = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}

func presetPolicy(s domain.Settings) *domain.Policy {
	p := s.PolicyFor(domain.BoxProxy, 1, domain.Rule{}, presetRepo).WithPreset()
	return &p
}

func hostOn(host string, port int, allow ...string) domain.Rule {
	r := domain.Rule{Name: "own", Hosts: []domain.HostPort{{Host: domain.HostPattern(host), Port: port}}}
	for _, a := range allow {
		r.Allow.Entries = append(r.Allow.Entries, domain.Entry{Methods: []domain.Method{"GET"}, Path: a})
	}
	return r
}

func TestAnEmptyRulesSectionReadsFromPresetHostsAndNeverWritesToThem(t *testing.T) {
	pol := presetPolicy(domain.Settings{})
	reads := []struct {
		host   string
		port   int
		method domain.Method
		path   string
	}{
		{"registry.npmjs.org", 443, "GET", "/left-pad"},
		{"registry.npmjs.org", 443, "HEAD", "/left-pad"},
		{"files.pythonhosted.org", 443, "GET", "/packages/ab/cd/pkg.whl"},
		{"registry-1.docker.io", 443, "GET", "/v2/library/alpine/manifests/3.20"},
		{"auth.docker.io", 443, "GET", "/token"},
		{"deb.debian.org", 80, "GET", "/debian/dists/stable/InRelease"},
		{"ocsp.digicert.com", 80, "GET", "/MFEwTzBNMEswSTAJBgUrDgMCGgUA"},
		{"github.com", 443, "GET", "/astral-sh/python-build-standalone/releases/download/20260101/cpython.tar.zst"},
		{"o1.o.lencr.org", 80, "GET", "/"},
	}
	for _, c := range reads {
		if v := decide(pol, c.host, c.port, c.method, c.path); v.pass == nil {
			t.Errorf("%s %s:%d%s was refused as %s", c.method, c.host, c.port, c.path, v.reason)
		}
	}
	for _, method := range []domain.Method{"POST", "PUT", "PATCH", "DELETE"} {
		v := decide(pol, "registry.npmjs.org", 443, method, "/-/v1/login")
		if v.pass != nil || v.reason != domain.DenyRequest || v.rule != "preset-npm" {
			t.Errorf("%s to a preset host: %+v", method, v)
		}
	}
	if v := decide(pol, "github.com", 443, "GET", "/example-org/secret.git/info/refs"); v.pass != nil {
		t.Error("the toolchain group opened GitHub past its release downloads")
	}
}

func TestAHostOutsideThePresetIsStillRefused(t *testing.T) {
	pol := presetPolicy(domain.Settings{})
	for _, host := range []string{"example.com", "evil-registry.npmjs.org", "npmjs.org", "upload.pypi.org", "uploads.github.com"} {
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
		Credentials: []domain.Credential{{Name: "npm-token", Value: domain.SecretSet}},
		Rules:       []domain.Rule{private},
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
	desk := s.PolicyFor(domain.DeskProxy, 1, domain.Rule{}, presetRepo).WithPreset()
	if got := covering(&desk, "registry.npmjs.org", 443); len(got) != 0 {
		t.Errorf("the desk proxy got %+v", got)
	}
	build := s.BuildPolicyFor(1, presetRepo).WithPreset()
	if v := decide(&build, "registry.npmjs.org", 443, "GET", "/left-pad"); v.pass == nil {
		t.Errorf("a warm build installs packages: %+v", v)
	}
}
