package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestEveryWordButAlertsAsksForCIResultsAtReadAndOnlyAlertsAsksForAlerts(t *testing.T) {
	for _, a := range []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest, domain.ForgeComment, domain.ForgeReview, domain.ForgeLabel} {
		s := domain.ScopeOf([]domain.ForgeAction{a})
		if s.Checks != domain.AccessRead || s.Statuses != domain.AccessRead || s.Alerts != "" {
			t.Errorf("%s asks %+v, want checks and commit statuses at read and no alerts", a, s)
		}
	}
	got := domain.ScopeOf([]domain.ForgeAction{domain.ForgeAlerts})
	if want := (domain.ForgeScope{Contents: domain.AccessRead, Alerts: domain.AccessRead}); got != want {
		t.Errorf("alerts asks %+v, want %+v: the repository and its alerts, no more", got, want)
	}
	both := domain.ScopeOf([]domain.ForgeAction{domain.ForgeRead, domain.ForgeAlerts})
	if both.Alerts != domain.AccessRead || both.Checks != domain.AccessRead || both.PullRequests != domain.AccessRead {
		t.Errorf("read and alerts ask %+v", both)
	}
}

func TestOnlyTheAreasAGrantCannotDoWithoutAreRequired(t *testing.T) {
	for area, optional := range map[domain.Area]bool{
		domain.AreaContents: false, domain.AreaPullRequests: false,
		domain.AreaChecks: true, domain.AreaStatuses: true, domain.AreaAlerts: true,
	} {
		if area.Optional() != optional {
			t.Errorf("%s optional = %v, want %v", area, area.Optional(), optional)
		}
	}
}

func TestAScopeTellsItsAreasInOneOrderAndAtReadInATry(t *testing.T) {
	s := domain.ScopeOf([]domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest, domain.ForgeAlerts})
	want := "contents: write and pull requests: write and checks: read and commit statuses: read and Dependabot alerts: read"
	if s.String() != want {
		t.Errorf("scope reads %q, want %q", s.String(), want)
	}
	if down := s.ReadOnly(); down.Contents != domain.AccessRead || down.PullRequests != domain.AccessRead || down.Alerts != domain.AccessRead || down.Checks != domain.AccessRead {
		t.Errorf("a Try asks %+v, want every area at read", down)
	}
}

func TestAlertsIsAWordThatNeedsNoOtherAndIsRefusedTwice(t *testing.T) {
	if a, err := domain.ParseForgeAction("alerts"); err != nil || a != domain.ForgeAlerts {
		t.Fatalf("alerts parsed as %q: %v", a, err)
	}
	for name, ok := range map[string][]domain.ForgeAction{"alone": {domain.ForgeAlerts}, "beside read": {domain.ForgeRead, domain.ForgeAlerts}} {
		if err := domain.ValidateForge(ok); err != nil {
			t.Errorf("alerts %s refused: %v", name, err)
		}
	}
	if err := domain.ValidateForge([]domain.ForgeAction{domain.ForgeAlerts, domain.ForgeAlerts}); err == nil {
		t.Error("alerts twice was accepted")
	}
}

func TestAlertsOpensItsAlertsPathOnAnotherRepositoryAndNoOther(t *testing.T) {
	const alerts = "GET /repos/example-org/shop-lib/dependabot/alerts"
	if got := entryTexts(domain.APIEntries(apiLib, []domain.ForgeAction{domain.ForgeAlerts})); !slices.Equal(got, []string{alerts}) {
		t.Errorf("alerts opens %q, want %q alone", got, alerts)
	}
	if got := entryTexts(domain.APIEntries(apiLib, []domain.ForgeAction{domain.ForgeRead})); slices.Contains(got, alerts) {
		t.Errorf("read opens the alerts row %q: it holds them already inside its own path", alerts)
	}
}
