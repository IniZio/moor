package main

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// proposeFor keeps a proposal of the settings over version base that task's agent made, as no tool yet makes one, and
// seeds the task a person started waiting on it.
func (s *settingsRig) proposeFor(task string, state domain.State, base int, text string) domain.Ask {
	s.t.Helper()
	s.seed(on(seeded(task, 5, state, "Kim"), shopWeb))
	got, err := s.store().AddAsk(context.Background(), domain.Ask{
		Task: domain.TaskID(task), Key: "t" + task, Kind: domain.AskPropose, Text: filesNote,
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: base, Text: text},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *settingsRig) decideFor(who *browser, ask domain.Ask, pick string) reply {
	s.t.Helper()
	path := "/inbox/tasks/" + string(ask.Task) + "/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	return who.call(hx(req{method: http.MethodPost, path: path, form: url.Values{"pick": {pick}}}))
}

func (s *settingsRig) stored(ask domain.Ask) domain.Ask {
	s.t.Helper()
	return s.storedAsk(string(ask.Task), ask.ID)
}

func TestAnApplyOfAProposalOfTheSettingsTiedToATaskSavesTheNextVersionUnderTheClickersNameAndTypesItToTheAgent(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, s.proposed)
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	got := s.current()
	versions := s.settingsVersions()
	if got.Version != 3 || got.Text != s.proposed || len(versions) != 3 {
		t.Fatalf("the settings are v%d with %d versions, want v3 holding the proposal's text exactly", got.Version, len(versions))
	}
	wantNote := "Applied proposal #" + strconv.FormatInt(ask.ID, 10) + " of task #25: Open the files host"
	if v := versions[0]; !strings.HasSuffix(string(v.SavedBy), "/3001") || v.Note != wantNote {
		t.Errorf("v3 is saved by %q with the note %q, want ana and %q", v.SavedBy, v.Note, wantNote)
	}
	end := s.stored(ask)
	want := "moor answer to ask " + strconv.FormatInt(ask.ID, 10) + ": Applied: v3 of the organisation settings is saved."
	if end.Answer != domain.ApplyAnswer || end.AnswerLine() != want || !owed(end.Delivery) {
		t.Errorf("the ask ended as %q typing %q (delivery %q), want Apply typing %q owed to the agent", end.Answer, end.AnswerLine(), end.Delivery, want)
	}
	if st := s.loadTask("25").State; st != domain.Running {
		t.Errorf("after the Apply the task is %s, want running", st)
	}
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusConflict)
}

func TestAStaleApplyOnATaskPageSaysTheOrganisationSettingsChangedFirst(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, s.proposed)
	s.ben.call(put("", 2, strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1))).has(t, http.StatusOK, `"version":3`)
	path := "/api/tasks/25/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	got := s.ana.call(req{method: http.MethodPost, path: path, json: true, body: `{"answer":"Apply"}`})
	got.has(t, http.StatusConflict, `"stale":"The organisation settings changed first, so nothing was applied."`)
	got.lacks(t, "saved task", "repository")
}

func TestADropOfAProposalOfTheSettingsTiedToATaskSavesNothingAndTypesNothingChanged(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, s.proposed)
	s.decideFor(s.ana, ask, domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	if cur := s.current(); cur.Version != 2 {
		t.Errorf("a drop moved the settings to v%d", cur.Version)
	}
	end := s.stored(ask)
	want := "moor answer to ask " + strconv.FormatInt(ask.ID, 10) + ": Dropped: a person dropped your proposal, so nothing changed."
	if end.Answer != domain.DropAnswer || end.AnswerLine() != want || !owed(end.Delivery) {
		t.Errorf("the ask ended as %q typing %q (delivery %q), want Drop typing %q", end.Answer, end.AnswerLine(), end.Delivery, want)
	}
	if st := s.loadTask("25").State; st != domain.Running {
		t.Errorf("after the Drop the task is %s, want running", st)
	}
}

func TestAnApplyOfAProposalOfTheSettingsTiedToATaskOverVersionsThatMovedOnEndsItStaleAndTellsTheAgent(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, s.proposed)
	moved := strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1)
	s.ben.call(put("", 2, moved)).has(t, http.StatusOK, `"version":3`)
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusOK, "The organisation settings changed first, so nothing was applied. Moved to Done.")
	if cur := s.current(); cur.Version != 3 || cur.Text != moved {
		t.Errorf("the settings are v%d %q, want ben's v3 untouched", cur.Version, cur.Text)
	}
	end := s.stored(ask)
	want := "moor answer to ask " + strconv.FormatInt(ask.ID, 10) + ": Not applied: the organisation settings moved on to v3 first, so nothing changed; call propose with target settings and no change to read it and propose again."
	if end.Answer != domain.StaleAnswer || end.AnswerLine() != want || !owed(end.Delivery) {
		t.Errorf("the ask ended as %q typing %q (delivery %q), want Stale typing %q", end.Answer, end.AnswerLine(), end.Delivery, want)
	}
	if st := s.loadTask("25").State; st != domain.Running {
		t.Errorf("after the stale Apply the task is %s, want running", st)
	}
}

func TestAnApplyOfATextTheChecksNowRefuseForATaskTiedProposalAnswers409AndLeavesTheAskOpen(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, "rules: [broken\n")
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusConflict, "the organisation settings now refuse the proposed text")
	if cur := s.current(); cur.Version != 2 {
		t.Errorf("a refused text moved the settings to v%d", cur.Version)
	}
	if end := s.stored(ask); end.Answered || end.Delivery != domain.AnswerInCall {
		t.Errorf("a refused check left %+v, want the ask open with nothing typed", end)
	}
	if st := s.loadTask("25").State; st != domain.Waiting {
		t.Errorf("after the refused Apply the task is %s, want it still waiting", st)
	}
}

func TestAProposalOfTheSettingsOfATaskThatEndedBeforeTheClickStillAppliesAndTypesNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("26", domain.Failed, 2, s.proposed)
	s.ana.call(get("", "/tasks/26")).has(t, http.StatusOK, "proposes a change to the organisation settings", `data-answer="Apply"`, `data-answer="Drop"`)
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	if cur := s.current(); cur.Version != 3 || cur.Text != s.proposed {
		t.Errorf("the settings are v%d, want v3 with the proposal's text", cur.Version)
	}
	end := s.stored(ask)
	if end.Answer != domain.ApplyAnswer || end.Decision != "" || owed(end.Delivery) {
		t.Errorf("the ask of the ended task is %+v, want Apply with no decision and nothing owed", end)
	}
	if st := s.loadTask("26").State; st != domain.Failed {
		t.Errorf("the ended task moved to %s", st)
	}
}
