package domain_test

import (
	"encoding/json"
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

func TestALackIsToldInPlainWordsOnceForEachThingItHides(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	r := domain.AccessRead
	ci := []domain.AreaAsk{{Area: domain.AreaChecks, Access: r}, {Area: domain.AreaStatuses, Access: r}}
	for name, c := range map[string]struct {
		lack domain.Lack
		want string
	}{
		"CI results": {
			domain.Lack{Repo: repo, Areas: ci},
			"CI results are not readable: the moor GitHub App on example-org lacks Checks: read and Commit statuses: read. An organisation owner can approve them in the App's settings.",
		},
		"half of CI": {
			domain.Lack{Repo: repo, Areas: ci[1:]},
			"CI results are only partly readable: the moor GitHub App on example-org lacks Commit statuses: read. An organisation owner can approve them in the App's settings.",
		},
		"alerts": {
			domain.Lack{Repo: repo, Areas: []domain.AreaAsk{{Area: domain.AreaAlerts, Access: r}}},
			"Dependabot alerts are not readable: the moor GitHub App on example-org lacks Dependabot alerts: read. An organisation owner can approve them in the App's settings.",
		},
		"both in one row": {
			domain.Lack{Repo: repo, Areas: append(slices.Clone(ci), domain.AreaAsk{Area: domain.AreaAlerts, Access: r})},
			"CI results are not readable: the moor GitHub App on example-org lacks Checks: read and Commit statuses: read. An organisation owner can approve them in the App's settings. " +
				"Dependabot alerts are not readable: the moor GitHub App on example-org lacks Dependabot alerts: read. An organisation owner can approve them in the App's settings.",
		},
	} {
		if got := c.lack.Detail(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if !(domain.Lack{}).None() || (domain.Lack{}).Detail() != "" {
		t.Error("a token that went without nothing says something")
	}
}

func TestATaskReadsBackTheLackItsNoteSaysAsPartOfItsAccess(t *testing.T) {
	task := domain.Task{ID: "7", Repo: apiOwn}
	note := func(text string) domain.EventRow {
		data, _ := json.Marshal(domain.NoteData{Text: text})
		return domain.EventRow{Task: "7", Kind: domain.KindNote, Data: data}
	}
	detail := "CI results are not readable: the moor GitHub App on example-org lacks Checks: read."
	got := domain.StartAccessOf(task, []domain.EventRow{note("desk up"), note(domain.NoteText(domain.PhaseGitHubAccess, detail))})
	if got.Lacks != detail {
		t.Errorf("lacks %q, want %q", got.Lacks, detail)
	}
	if none := domain.StartAccessOf(task, []domain.EventRow{note("desk up")}); none.Lacks != "" {
		t.Errorf("a task with no such note lacks %q", none.Lacks)
	}
}
