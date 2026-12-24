package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAKeptProposalOfEachDocumentNamesItsTitleTargetAndAddress(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		file                string
		title, target, href string
	}{
		{"a saved task", "tasks/regression-check.yaml", "Edit of saved task", "Regression check", "/task-specs/regression-check"},
		{"a repository spec", "", "Edit of repository settings", "Repository settings", "/repositories"},
		{"the organisation settings", domain.SettingsDoc, "Edit of organisation settings", "Organisation settings", "/settings/yaml"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kept := domain.KeptProposal{Text: "Open the files host.", Spec: &domain.SpecChange{File: tc.file, Base: 3, Text: "x"}}
			row := armProposalRowOf(kept, "oursky/os-agent", true, savedTaskOf)
			if row.Title != tc.title || row.Target != tc.target || row.TargetHref != tc.href {
				t.Errorf("row = %q, %q, %q; want %q, %q, %q", row.Title, row.Target, row.TargetHref, tc.title, tc.target, tc.href)
			}
		})
	}
}
