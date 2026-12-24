package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const installedSettings = "credentials:\n  github:\n    github_app: {app_id: 12345}\nrules:\n  npm:\n    hosts: [registry.npmjs.org]\n    allow: [\"GET /**\"]\n"

func holds(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q: %s", want, text)
		}
	}
}

func TestTheSeededProposalOfTheSettingsMakesTheFirstVersionWhenNoneIsSaved(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := seedSettingsProposal(ctx, db, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	asks, err := db.Asks(ctx, "")
	if err != nil || len(asks) != 1 || asks[0].Spec.Base != 1 || !strings.Contains(asks[0].Spec.Text, "files-host") {
		t.Errorf("asks of no task %+v, %v; want one over v1", asks, err)
	}
}

// seededSettingsProposal seeds the proposal twice over installed settings in a schema of its own, and gives the versions
// of the settings, newest first, and the asks of no task.
func seededSettingsProposal(t *testing.T, now time.Time) ([]domain.SettingsVersion, []domain.Ask) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err := db.SaveSettings(ctx, domain.SettingsWrite{Text: installedSettings, By: "seed", At: now}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := seedSettingsProposal(ctx, db, now); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := db.SettingsVersions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	asks, err := db.Asks(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	return versions, asks
}

func TestTheSeededProposalOfTheSettingsIsOpenOverTheNewestVersionByAServiceAndSeedsOnce(t *testing.T) {
	now := time.Now().UTC()
	versions, asks := seededSettingsProposal(t, now)
	if len(versions) != 2 || versions[0].SavedBy != "Mia" || len(asks) != 1 {
		t.Fatalf("versions %+v and asks %+v; want the installed version and one Mia saved, and the one proposal, from two seeds", versions, asks)
	}
	a := asks[0]
	if a.Answered || a.From != domain.ServicePerson("nightly") || !a.Taskless() || a.Spec.Kind() != domain.SettingsKind || a.Spec.Base != 2 {
		t.Errorf("proposal %+v over %+v; want an open one by the service nightly over v2", a, a.Spec)
	}
	holds(t, a.Spec.Text, "github_app", "registry.npmjs.org", "files-host", "files.example.com", "cdn.example.com", "uploads.example.com", "graphql_mutations: []")
	holds(t, versions[0].Text, "staging.example.com")
	if strings.Contains(versions[0].Text, "files-host") || strings.Contains(versions[0].Text, "graphql_mutations") {
		t.Errorf("the version it is over holds the changes: %s", versions[0].Text)
	}
	aud := domain.Audience{
		Named:  func(domain.Ask) []domain.Person { return nil },
		Savers: func(string) []domain.Person { return []domain.Person{versions[0].SavedBy, versions[1].SavedBy} },
	}
	if got := domain.InboxOf(domain.InboxInput{Me: "Mia", Aud: aud, Asks: asks, Now: now, Since: now.AddDate(0, 0, -1)}).Waiting; len(got) != 1 {
		t.Errorf("waiting for Mia = %+v, want the proposal", got)
	}
}
