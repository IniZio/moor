package proxy_test

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

var libAlerts = wire.APIGrant{Host: "github.com", Path: "example-org/shop-lib", Actions: []string{"alerts"}}

func TestTheAlertsWordOnAnotherRepositoryOpensItsAlertsListAndNothingElse(t *testing.T) {
	g := grantRig(t, libAlerts)
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/shop-lib/dependabot/alerts", nil); code != http.StatusCreated {
		t.Fatalf("the alerts of the granted repository: %d %q, want the forge's answer", code, got)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/repos/example-org/shop-lib/contents/README.md"},
		{http.MethodGet, "/repos/example-org/shop-lib/pulls"},
		{http.MethodPatch, "/repos/example-org/shop-lib/dependabot/alerts/3"},
		{http.MethodGet, "/repos/example-org/ui-kit/dependabot/alerts"},
	} {
		if code, got := g.sendTo(t, c.method, "https://api.github.com"+c.path, []byte("{}")); code != http.StatusForbidden {
			t.Errorf("%s %s: %d %q, want 403 for a path alerts does not open", c.method, c.path, code, got)
		}
	}
}

func TestTheAlertsOfTheTasksOwnRepositoryAreInsideSettingsRead(t *testing.T) {
	g := grantRig(t)
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/shop-web/dependabot/alerts?state=open", nil); code != http.StatusCreated {
		t.Fatalf("the own repository's alerts: %d %q, want the forge's answer from GET /repos/{repo}/**", code, got)
	}
}
