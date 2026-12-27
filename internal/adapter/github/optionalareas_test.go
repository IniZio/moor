package github_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const shopWeb = "example-org/shop-web"

var (
	rd  = domain.AccessRead
	ci  = domain.ForgeScope{Contents: rd, PullRequests: rd, Checks: rd, Statuses: rd}
	req = map[string]string{"contents": "read", "pull_requests": "read"}
)

func mint(t *testing.T, r *rig, scope domain.ForgeScope) (domain.CredentialValue, map[string]string) {
	t.Helper()
	v, err := r.adapter.MintTask(context.Background(), shopWeb, scope)
	if err != nil {
		t.Fatalf("mint for %v: %v", scope, err)
	}
	asked := r.fake.TokenRequests()
	if len(asked) != 1 {
		t.Fatalf("token requests %+v, want one", asked)
	}
	return v, asked[0].Permissions
}

func TestAnInstallationWithoutChecksAndStatusesStillGivesATokenThatNamesNeither(t *testing.T) {
	r := newRig(t)
	r.fake.Grant(map[string]string{"contents": "write", "pull_requests": "write"})
	v, perms := mint(t, r, ci)
	if v.Value != "fake-token-4242" || !reflect.DeepEqual(perms, req) {
		t.Fatalf("token %q asked %v, want a token asking %v", v.Value, perms, req)
	}
	want := []domain.AreaAsk{{Area: domain.AreaChecks, Access: rd}, {Area: domain.AreaStatuses, Access: rd}}
	if !reflect.DeepEqual(v.Lack.Areas, want) || v.Lack.Repo.Path != shopWeb {
		t.Errorf("lack %+v, want %v on %s", v.Lack, want, shopWeb)
	}
}

func TestTheDefaultInstallationGivesCIAsChecksAloneAndSaysStatusesAreLacking(t *testing.T) {
	r := newRig(t)
	v, perms := mint(t, r, ci)
	want := map[string]string{"contents": "read", "pull_requests": "read", "checks": "read"}
	if !reflect.DeepEqual(perms, want) {
		t.Fatalf("asked %v, want %v: the default installation holds checks at write and no commit statuses", perms, want)
	}
	if len(v.Lack.Areas) != 1 || v.Lack.Areas[0].Area != domain.AreaStatuses {
		t.Errorf("lack %+v, want commit statuses alone", v.Lack)
	}
}

func TestAnInstallationWithChecksAndStatusesGetsThemAskedAsRead(t *testing.T) {
	for name, held := range map[string]map[string]string{
		"at read":  {"contents": "read", "pull_requests": "read", "checks": "read", "statuses": "read"},
		"at write": {"contents": "write", "pull_requests": "write", "checks": "write", "statuses": "write"},
	} {
		r := newRig(t)
		r.fake.Grant(held)
		v, perms := mint(t, r, ci)
		want := map[string]string{"contents": "read", "pull_requests": "read", "checks": "read", "statuses": "read"}
		if !reflect.DeepEqual(perms, want) || !v.Lack.None() {
			t.Errorf("held %s: asked %v with lack %+v, want %v and no lack", name, perms, v.Lack, want)
		}
	}
}

func TestAnOptionalAreaIsAskedOnlyAtALevelTheInstallationCovers(t *testing.T) {
	r := newRig(t)
	r.fake.Grant(map[string]string{"contents": "write", "pull_requests": "write", "checks": "read"})
	v, perms := mint(t, r, domain.ForgeScope{Contents: rd, PullRequests: rd, Checks: domain.AccessWrite})
	if !reflect.DeepEqual(perms, req) || len(v.Lack.Areas) != 1 || v.Lack.Areas[0].Title() != "Checks: write" {
		t.Errorf("asked %v with lack %+v: checks held at read cannot be asked at write", perms, v.Lack)
	}
}

func TestARequiredAreaTheInstallationLacksIsStillAskedAndRefused(t *testing.T) {
	r := newRig(t)
	r.fake.Grant(map[string]string{"pull_requests": "read", "checks": "read"})
	_, _, err := r.adapter.TaskToken(context.Background(), shopWeb, ci)
	wantRefusal(t, err, "422", "contents: read and pull requests: read and checks: read", "organisation owner can grant")
	if got := r.fake.TokenRequests(); len(got) != 1 || got[0].Permissions["contents"] != "read" {
		t.Errorf("token requests %+v, want one that asks contents", got)
	}
}

func TestOnlyTheAlertsWordAsksForDependabotAlertsAndOnlyWhereTheInstallationHoldsThem(t *testing.T) {
	held := map[string]string{"contents": "write", "pull_requests": "write", "vulnerability_alerts": "read"}
	for name, c := range map[string]struct {
		scope domain.ForgeScope
		want  map[string]string
	}{
		"read does not":    {domain.ScopeOf([]domain.ForgeAction{domain.ForgeRead}), req},
		"alerts does":      {domain.ScopeOf([]domain.ForgeAction{domain.ForgeAlerts}), map[string]string{"contents": "read", "vulnerability_alerts": "read"}},
		"read and alerts":  {domain.ScopeOf([]domain.ForgeAction{domain.ForgeRead, domain.ForgeAlerts}), map[string]string{"contents": "read", "pull_requests": "read", "vulnerability_alerts": "read"}},
		"push and comment": {domain.ScopeOf([]domain.ForgeAction{domain.ForgePush, domain.ForgeComment}), map[string]string{"contents": "write", "pull_requests": "write"}},
	} {
		r := newRig(t)
		r.fake.Grant(held)
		_, perms := mint(t, r, c.scope)
		if !reflect.DeepEqual(perms, c.want) {
			t.Errorf("%s: asked %v, want %v", name, perms, c.want)
		}
	}
	r := newRig(t)
	r.fake.Grant(map[string]string{"contents": "read", "pull_requests": "read"})
	v, perms := mint(t, r, domain.ScopeOf([]domain.ForgeAction{domain.ForgeRead, domain.ForgeAlerts}))
	if !reflect.DeepEqual(perms, req) || !slices.ContainsFunc(v.Lack.Areas, func(k domain.AreaAsk) bool { return k.Area == domain.AreaAlerts }) {
		t.Errorf("an installation without alerts: asked %v with lack %+v, want %v and the alerts lacking", perms, v.Lack, req)
	}
}
