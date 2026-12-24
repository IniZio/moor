package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARepoSpecProposalPostedToTheDeskAskRouteWithAHiddenCharacterOnAnAddedLineIsRefusedAndKeepsNothing(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	hidden := specFonts + "# note" + string(rune(0x202e)) + "\n"
	line := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
	a.proposeSpec("41", "s1", "Allow fonts.example.com", hidden).has(t, http.StatusConflict, hiddenLineWords+strconv.Itoa(line))
	if got := a.asksOf("41"); len(got) != 0 {
		t.Fatalf("asks %+v, want none kept", got)
	}
}

func TestADeskAskRouteRepoSpecProposalWhoseKeyAnAskOfAnOlderPortalHoldsWithNoVersionIsANewAskOnce(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	old := domain.Ask{Task: "41", Key: "s1", Kind: domain.AskPropose, Text: "Allow fonts.example.com", Spec: &domain.SpecChange{Base: 1, Text: specFonts}}
	if _, err := a.store().AddAsk(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	first := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	if again := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts); again.ID != first.ID {
		t.Errorf("the repeat opened ask %d after %d", again.ID, first.ID)
	}
	got, err := a.store().Asks(context.Background(), "41")
	if err != nil || len(got) != 2 || got[0].Key != "s1" || got[1].Key != "s1@v1" || got[1].ID != first.ID {
		t.Fatalf("asks %+v (%v), want the older ask under s1 and one new ask under s1@v1", got, err)
	}
}
