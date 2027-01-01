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
		"\".\" on the Box's repository":               {ForgeGrant{Here: true, Actions: push}, shopWeb, ""},
		"a repository the maker only reads":           {ForgeGrant{Repo: docs, Actions: []ForgeAction{ForgeRead}}, Repo{}, "cannot grant"},
		"a repository the App is not installed on":    {ForgeGrant{Repo: elsewhere, Actions: []ForgeAction{ForgeRead}}, Repo{}, "not installed on example-org/elsewhere"},
		"\".\" on a Box with no repository":           {ForgeGrant{Here: true, Actions: []ForgeAction{ForgeRead}}, Repo{}, "no repository"},
	} {
		got := BoxGrantRefusalOnLastReach(c.g, c.own, installed, maker)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused %q, want %q", name, got, c.want)
		}
	}
	spec := BoxSpec{Forge: []ForgeGrant{{Here: true, Actions: push}, {Repo: elsewhere, Actions: push}}}
	if got := spec.Grants(shopWeb, installed, maker); len(got) != 1 || got[0].Here || got[0].Repo != shopWeb {
		t.Errorf("the grants that stand are %+v, want push on shop-web named", got)
	}
}

var (
	shopWebRepo = Repo{Host: "github.com", Path: "example-org/shop-web"}
	pushShopWeb = ForgeGrant{Repo: shopWebRepo, Actions: []ForgeAction{ForgeRead, ForgePush}}
)

// pushSightAged is a maker who pushes to each of repos, as read age ago.
func pushSightAged(age time.Duration, repos ...Repo) Sight {
	at := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	access := make([]RepoAccess, len(repos))
	for i, r := range repos {
		access[i] = RepoAccess{Repo: r, Push: true}
	}
	return SightOf(Reach{Repos: access, FetchedAt: at.Add(-age)}, "GitHub", at)
}

func TestAMakerWhoseGitHubRepositoriesWereReadTooLongAgoCannotSaveAGrant(t *testing.T) {
	installed := []Repo{shopWebRepo}
	want := "This change grants read and push on example-org/shop-web, which you cannot grant: GitHub has not answered since 12:00, so you cannot save a grant until it does."
	if got := BoxGrantRefusal(pushShopWeb, Repo{}, installed, pushSightAged(2*time.Hour, shopWebRepo)); got != want {
		t.Errorf("a save on a reach read two hours ago is refused %q, want %q", got, want)
	}
	if got := BoxGrantRefusal(pushShopWeb, Repo{}, installed, pushSightAged(time.Minute, shopWebRepo)); got != "" {
		t.Errorf("a save on a reach read a minute ago is refused %q, want it to stand", got)
	}
}

func TestABoxKeepsItsGrantAfterItsMakersReachGrowsOld(t *testing.T) {
	spec := BoxSpec{Forge: []ForgeGrant{pushShopWeb}}
	if got := spec.Grants(Repo{}, []Repo{shopWebRepo}, pushSightAged(30*24*time.Hour, shopWebRepo)); len(got) != 1 || got[0].Repo != shopWebRepo {
		t.Errorf("the grants composed on a reach read a month ago are %+v, want push on shop-web", got)
	}
}

func TestABoxLosesItsGrantOnceItsMakersReachNoLongerHoldsTheRepository(t *testing.T) {
	spec := BoxSpec{Forge: []ForgeGrant{pushShopWeb}}
	docs := Repo{Host: "github.com", Path: "example-org/docs"}
	if got := spec.Grants(Repo{}, []Repo{shopWebRepo}, pushSightAged(time.Minute, docs)); len(got) != 0 {
		t.Errorf("the grants composed on a reach without shop-web are %+v, want none", got)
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
