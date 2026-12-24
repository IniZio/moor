package domain

import (
	"slices"
	"testing"
	"time"
)

func settingsProposal(note string) Ask {
	return Ask{ID: 4, Kind: AskPropose, From: ServicePerson("nightly"), Text: note, Created: inboxAt, Spec: &SpecChange{File: SettingsDoc, Base: 3, Text: "x"}}
}

// settingsReach is who sees the proposal ask as waiting, of the people who saved the settings, a service that saved them
// and the agent, a watcher of a saved task, a person with push, and named, whom the note names.
func settingsReach(ask Ask, named ...Person) (waiting map[Person]InboxItem, asked []string) {
	aud := audience(map[Person]Watches{"Mia": {SpecScope("settings"): true, SpecScope("pr-evidence"): true}}, []Person{"Ana"}, named...)
	aud.Savers = func(file string) []Person {
		asked = append(asked, file)
		return []Person{"Ken", ServicePerson("nightly"), "agent", "Ken"}
	}
	waiting = map[Person]InboxItem{}
	for _, p := range []Person{"Ken", "Bea", "Mia", "Ana", "agent", ServicePerson("nightly")} {
		if got := InboxOf(InboxInput{Me: p, Aud: aud, Asks: []Ask{ask}, Since: inboxAt.Add(-time.Hour)}).Waiting; len(got) == 1 {
			waiting[p] = got[0]
		}
	}
	return waiting, asked
}

func TestAProposalOfTheSettingsReachesThePeopleWhoSavedThemAndDecideAndNoOneElse(t *testing.T) {
	t.Parallel()
	got, asked := settingsReach(settingsProposal("Open the files host for @nightly"), ServicePerson("nightly"))
	if len(got) != 1 || got["Ken"].Kind != InboxProposal || got["Ken"].Why != "You saved the organisation settings" || got["Ken"].Task.Spec != nil || got["Ken"].Task.ID != "" {
		t.Fatalf("who waits for it = %+v, want Ken, who saved the settings, alone", got)
	}
	if !slices.Contains(asked, SettingsDoc) {
		t.Errorf("the savers were asked about %q, want the settings", asked)
	}
}

func TestAPersonTheNoteNamesGetsAProposalOfTheSettingsWhenTheyDecide(t *testing.T) {
	t.Parallel()
	got, _ := settingsReach(settingsProposal("Open the files host, @Bea?"), "Bea", ServicePerson("nightly"), "agent")
	if len(got) != 1 || got["Bea"].Why != "The agent named you" {
		t.Errorf("who waits for it = %+v, want Bea alone: a service or the agent the note names does not decide", got)
	}
}
