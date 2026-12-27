package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestSameHostsComparesHostsAloneInAnyOrder(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	feed := domain.HostAllow{Host: domain.HostPort{Host: "advisories.example.org"}, Allow: domain.DefaultHostAllow()}
	fonts := domain.HostAllow{Host: domain.HostPort{Host: "fonts.example.com"}, Allow: domain.DefaultHostAllow()}
	base := domain.TaskSpec{
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush}}},
		Hosts: []domain.HostAllow{feed, fonts},
	}
	for _, c := range []struct {
		name string
		spec domain.TaskSpec
		same bool
	}{
		{"other forge grants", domain.TaskSpec{Forge: []domain.ForgeGrant{{Repo: shop, Actions: []domain.ForgeAction{domain.ForgeRead}}}, Hosts: base.Hosts}, true},
		{"no forge grants", domain.TaskSpec{Hosts: base.Hosts}, true},
		{"hosts reordered", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{fonts, feed}}, true},
		{"a host added", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed, fonts, {Host: domain.HostPort{Host: "other.example.org"}}}}, false},
		{"a host removed", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed}}, false},
		{"a host allowing other requests", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed, {Host: fonts.Host}}}, false},
		{"no hosts", domain.TaskSpec{Forge: base.Forge}, false},
	} {
		if got := base.SameHosts(c.spec); got != c.same {
			t.Errorf("%s: same %v, want %v", c.name, got, c.same)
		}
		if got := c.spec.SameHosts(base); got != c.same {
			t.Errorf("%s, turned around: same %v, want %v", c.name, got, c.same)
		}
	}
}

func TestSamePermissionsComparesForgeGrantsAndHostsInAnyOrder(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	read, push := domain.ForgeRead, domain.ForgePush
	feed := domain.HostAllow{Host: domain.HostPort{Host: "advisories.example.org"}, Allow: domain.DefaultHostAllow()}
	fonts := domain.HostAllow{Host: domain.HostPort{Host: "fonts.example.com"}, Allow: domain.DefaultHostAllow()}
	here := domain.ForgeGrant{Here: true, Actions: []domain.ForgeAction{read, push}}
	lib := domain.ForgeGrant{Repo: shop, Actions: []domain.ForgeAction{read}}
	base := domain.TaskSpec{Prompt: "a", Forge: []domain.ForgeGrant{here, lib}, Hosts: []domain.HostAllow{feed, fonts}}
	for _, c := range []struct {
		name string
		spec domain.TaskSpec
		same bool
	}{
		{"another prompt", domain.TaskSpec{Prompt: "b", Forge: base.Forge, Hosts: base.Hosts}, true},
		{"grants and hosts reordered", domain.TaskSpec{
			Forge: []domain.ForgeGrant{lib, {Here: true, Actions: []domain.ForgeAction{push, read}}},
			Hosts: []domain.HostAllow{fonts, feed},
		}, true},
		{"a host added", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed, fonts, {Host: domain.HostPort{Host: "other.example.org"}}}}, false},
		{"a host removed", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed}}, false},
		{"a host allowing other requests", domain.TaskSpec{Forge: base.Forge, Hosts: []domain.HostAllow{feed, {Host: fonts.Host}}}, false},
		{"an action dropped", domain.TaskSpec{Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{read}}, lib}, Hosts: base.Hosts}, false},
		{"a default branch push added", domain.TaskSpec{
			Forge: []domain.ForgeGrant{{Here: true, Actions: here.Actions, DefaultPaths: []string{"docs/**"}}, lib},
			Hosts: base.Hosts,
		}, false},
		{"no permissions", domain.TaskSpec{Prompt: "a"}, false},
	} {
		if got := base.SamePermissions(c.spec); got != c.same {
			t.Errorf("%s: same %v, want %v", c.name, got, c.same)
		}
		if got := c.spec.SamePermissions(base); got != c.same {
			t.Errorf("%s, turned around: same %v, want %v", c.name, got, c.same)
		}
	}
}
