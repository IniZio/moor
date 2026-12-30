package store

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestASettingsProposalReadsBackWithFileSettingsItsBaseAndItsTextAndLeavesTheOlderColumnsEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	in := domain.Ask{
		Key: "k1", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Open the files host\nThe agent needs it",
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 3, Text: "rules:\n  files:\n    hosts: [files.example.com]\n"},
	}
	got, err := s.AddAsk(ctx, in)
	if err != nil || got.Spec == nil || *got.Spec != *in.Spec || got.Task != "" || !got.Taskless() || got.Spec.Kind() != domain.SettingsKind {
		t.Fatalf("ask %+v (%v), want the settings change back with no task", got, err)
	}
	if list, err := s.Asks(ctx, ""); err != nil || len(list) != 1 || list[0].Spec == nil || *list[0].Spec != *in.Spec {
		t.Fatalf("asks %+v (%v), want the settings change read from the table", list, err)
	}
	// An older build reads the repository spec and task spec columns only, so it never applies this one to either.
	if n := count(t, s, "SELECT count(*) FROM asks WHERE call_key = 'k1' AND doc = 'settings' AND doc_base = 3 AND repo_spec_base IS NULL AND repo_spec_text IS NULL "+
		"AND task_spec_file IS NULL AND task_spec_base IS NULL AND task_spec_text IS NULL"); n != 1 {
		t.Errorf("%d rows with only doc, doc_base and doc_text set, want 1", n)
	}
}
