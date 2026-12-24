package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheTaskPageNamesTheOrganisationSettingsForAProposalOfThem(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.proposeFor("25", domain.Waiting, 2, s.proposed)
	page := s.ana.call(get("", "/tasks/25"))
	page.has(t, http.StatusOK, "proposes a change to the organisation settings", "over v2", "Open the files host", `data-answer="Apply"`)
	if strings.Contains(page.body, "this repository&#39;s settings") {
		t.Errorf("the page of a settings proposal names the repository settings")
	}
}
