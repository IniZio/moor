package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// proposalOver is what a person's agent sends with no task: a change of file over v1.
func proposalOver(file string) domain.Ask {
	return domain.Ask{
		Key: "k1", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Reword it",
		Spec: &domain.SpecChange{File: file, Base: 1, Text: "prompt: Show plain evidence.\n"},
	}
}

func TestAnAgentOnAPortalThatKeepsNoOrganisationSettingsIsToldSoAndNoProposalIsKept(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	bare := asks{db: s.store()}
	_, err := bare.ProposeTaskless(context.Background(), proposalOver(domain.SettingsDoc))
	if !errors.Is(err, domain.ErrRefused) || err.Error() != "transition refused: this portal keeps no organisation settings" {
		t.Errorf("the proposal is refused with %v, want the line that says this portal keeps no organisation settings", err)
	}
	if got := s.asksOfNoTask(); len(got) != 0 {
		t.Errorf("the refused proposal kept %+v, want none", got)
	}
}

func TestAnAgentThatProposesATasksOwnSpecFileOrARepositorySpecWithNoTaskIsToldWhichFileItMayNotChange(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	kept := asks{db: s.store(), taskSpecs: taskspec.New(s.store(), taskSpecParser{}, systemClock{})}
	for name, file := range map[string]string{"a task's own spec file": domain.OwnSpecFile("21"), "a repository spec": ""} {
		_, err := kept.ProposeTaskless(context.Background(), proposalOver(file))
		want := "transition refused: a proposal with no task changes a saved task or the organisation settings, not " + file
		if !errors.Is(err, domain.ErrRefused) || err.Error() != want {
			t.Errorf("%s: the proposal is refused with %v, want %q", name, err, want)
		}
		if got := s.asksOfNoTask(); len(got) != 0 {
			t.Errorf("%s: the refused proposal kept %+v, want none", name, got)
		}
	}
}
