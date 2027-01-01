package domain

import (
	"strings"
	"testing"
	"time"
)

func TestABoxGrantStandsOnlyOnAnInstalledRepositoryItsMakerPushesTo(t *testing.T) {
	shopWeb, docs, elsewhere := Repo{Host: "github.com", Path: "example-org/shop-web"}, Repo{Host: "github.com", Path: "example-org/docs"}, Repo{Host: "github.com", Path: "example-org/elsewhere"}
	at := time.Now()
	maker := SightOf(Reach{Repos: []RepoAccess{{Repo: shopWeb, Push: true}, {Repo: docs}}, FetchedAt: at.Add(-2 * time.Hour)}, "GitHub", at)
	installed := []Repo{shopWeb, docs}
	push := []ForgeAction{ForgeRead, ForgePush}
	for name, c := range map[string]struct {
		g    ForgeGrant
		own  Repo
		want string
	}{
		"push where the maker pushes, read hours ago": {ForgeGrant{Repo: shopWeb, Actions: push}, Repo{}, ""},
		"\".\" on the Box's repository":                 {ForgeGrant{Here: true, Actions: push}, shopWeb, ""},
		"a repository the maker only reads":            {ForgeGrant{Repo: docs, Actions: []ForgeAction{ForgeRead}}, Repo{}, "cannot grant"},
		"a repository the App is not installed on":     {ForgeGrant{Repo: elsewhere, Actions: []ForgeAction{ForgeRead}}, Repo{}, "not installed on example-org/elsewhere"},
		"\".\" on a Box with no repository":             {ForgeGrant{Here: true, Actions: []ForgeAction{ForgeRead}}, Repo{}, "no repository"},
	} {
		got := BoxGrantRefusal(c.g, c.own, installed, maker)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused %q, want %q", name, got, c.want)
		}
	}
	spec := BoxSpec{Forge: []ForgeGrant{{Here: true, Actions: push}, {Repo: elsewhere, Actions: push}}}
	if got := spec.Grants(shopWeb, installed, maker); len(got) != 1 || got[0].Here || got[0].Repo != shopWeb {
		t.Errorf("the grants that stand are %+v, want push on shop-web named", got)
	}
}

func TestAGrantAddedOrWidenedIsMoreAndOneDroppedOrNarrowedIsNot(t *testing.T) {
	docs := Repo{Host: "github.com", Path: "example-org/docs"}
	read := []ForgeGrant{{Repo: docs, Actions: []ForgeAction{ForgeRead}}}
	push := []ForgeGrant{{Repo: docs, Actions: []ForgeAction{ForgeRead, ForgePush}}}
	for name, c := range map[string]struct {
		was, now []ForgeGrant
		more     bool
	}{
		"added":    {nil, read, true},
		"widened":  {read, push, true},
		"same":     {push, push, false},
		"narrowed": {push, read, false},
		"dropped":  {read, nil, false},
	} {
		if got := GrantsMore(c.was, c.now); got != c.more {
			t.Errorf("%s: more %v, want %v", name, got, c.more)
		}
	}
}
