package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAPortalThatKeepsNoOrganisationSettingsRefusesTheApplyOfTheirProposalAndLeavesItOpen(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.propose(2, s.proposed)
	bare := asks{db: s.store()}
	_, err := bare.Answer(context.Background(), "", ask.ID, domain.ApplyAnswer, "Ana", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || err.Error() != "transition refused: this portal keeps no organisation settings" {
		t.Errorf("the Apply is refused with %v, want the line that says this portal keeps no organisation settings", err)
	}
	if cur := s.current(); cur.Version != 2 {
		t.Errorf("the refused Apply moved the settings to v%d", cur.Version)
	}
	if got := s.ask(); got.Answered {
		t.Errorf("the ask ended as %q, want it open", got.Answer)
	}
}
