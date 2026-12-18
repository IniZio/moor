package domain_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAListOfAForgeNotSetUpPointsToSettingsOnlyBeforeAnyGoodFetch(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	none := domain.RepositoryList{Failure: domain.ErrNotConnected.Error(), NotConnected: true}
	want := "GitHub is not connected yet. Add the GitHub App in Connections to pick a repository."
	if got := none.Note(now); got != want {
		t.Errorf("note = %q, want %q", got, want)
	}
	lead, tail, ok := none.NotConnectedParts()
	if !ok || lead+"Connections"+tail != want {
		t.Errorf("parts = %q, %q, %v, want the note split around Settings", lead, tail, ok)
	}
	stale := domain.RepositoryList{FetchedAt: now.Add(-3 * time.Minute), Failure: "the forge app is not set up", NotConnected: true}
	if got, want := stale.Note(now), "The repository list is 3 minutes old: the forge app is not set up."; got != want {
		t.Errorf("stale note = %q, want %q", got, want)
	}
	if _, _, ok := stale.NotConnectedParts(); ok {
		t.Error("a list that once worked is not a first-run list")
	}
	other := domain.RepositoryList{Failure: "GitHub could not be reached (rate limit)"}
	if got, want := other.Note(now), "There is no repository list yet: GitHub could not be reached (rate limit)."; got != want {
		t.Errorf("other failure note = %q, want %q", got, want)
	}
}
