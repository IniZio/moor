package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

const filesNote = "Open the files host\nThe agent needs it for its report"

// settingsRig is a portal whose settings ana saved as v2, so she is among the people who saved them, with ben who did
// not and a service token named nightly. proposed is the text of v2 with one more rule, as a save would render it.
type settingsRig struct {
	*reachRig
	ana, ben *browser
	svc      string
	proposed string
}

func newSettingsRig(t *testing.T) *settingsRig { return newSettingsRigWith(t, nil) }

// newSettingsRigWith is newSettingsRig with tune, when set, changing the portal's config first.
func newSettingsRigWith(t *testing.T, tune func(*config)) *settingsRig {
	t.Helper()
	r := reachAppWith(t, tune)
	s := &settingsRig{reachRig: r, ana: r.as(ana), ben: r.as(ben)}
	s.svc = s.ana.mint("nightly")
	cur := s.current()
	s.ana.call(put("", cur.Version, cur.Text+"rules:\n  shop-staging:\n    hosts: [api.example.com]\n    allow:\n      - \"GET /**\"\n")).has(t, http.StatusOK, `"version":2`)
	v2 := s.current()
	_, rule, _ := strings.Cut(v2.Text, "  shop-staging:")
	s.proposed = v2.Text + "  files-host:" + strings.ReplaceAll(rule, "api.example.com", "files.example.com")
	return s
}

func (s *settingsRig) current() current {
	s.t.Helper()
	w := s.ana.call(get("", "/api/settings"))
	var c current
	if err := json.Unmarshal([]byte(w.body), &c); err != nil || w.code != http.StatusOK {
		s.t.Fatalf("current: %d %q %v", w.code, w.body, err)
	}
	return c
}

// propose keeps a proposal of the settings over version base by the service token, as no tool yet makes one.
func (s *settingsRig) propose(base int, text string) domain.Ask {
	s.t.Helper()
	got, err := s.store().AddAsk(context.Background(), domain.Ask{
		Key: "k" + text[:8], Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: filesNote,
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: base, Text: text},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *settingsRig) decide(who *browser, pick string) reply {
	s.t.Helper()
	return who.call(hx(req{method: http.MethodPost, path: "/inbox/asks/1/answer", form: url.Values{"pick": {pick}}}))
}

func (s *settingsRig) ask() domain.Ask {
	s.t.Helper()
	list, err := s.store().Asks(context.Background(), "")
	if err != nil || len(list) != 1 {
		s.t.Fatalf("the asks of no task are %+v (%v), want the one proposal", list, err)
	}
	return list[0]
}

func TestAPersonAppliesAProposalOfTheSettingsAsTheNextVersionUnderTheirNameWithTheAsksNumber(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	s.ana.call(get("", "/inbox?item=ask-1")).has(t, http.StatusOK, waiting(1), "nightly proposes a change to Organisation settings", "Open the files host", "files.example.com",
		"Version 2 → 3", "Apply to v3", `href="/settings/yaml"`, "Open settings", "You saved the organisation settings")
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	got := s.current()
	versions := s.settingsVersions()
	if got.Version != 3 || got.Text != s.proposed || len(versions) != 3 {
		t.Fatalf("the settings are v%d with %d versions, want v3 holding the proposal's text exactly", got.Version, len(versions))
	}
	if v := versions[0]; !strings.HasSuffix(string(v.SavedBy), "/3001") || v.Note != "Applied proposal #1: Open the files host" {
		t.Errorf("v3 is saved by %q with the note %q, want ana and the note with the ask's number", v.SavedBy, v.Note)
	}
	if a := s.ask(); a.Answer != domain.ApplyAnswer || !strings.HasSuffix(string(a.By), "/3001") {
		t.Errorf("the ask ended as %q by %q", a.Answer, a.By)
	}
	s.ana.call(get("", "/inbox?list=done")).has(t, http.StatusOK, "You applied: Open the files host")
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusConflict)
}

func TestAServiceTokenCannotApplyAProposalOfTheSettings(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	got := s.do(req{method: http.MethodPost, path: "/inbox/asks/1/answer", form: url.Values{"pick": {domain.ApplyAnswer}}, headers: map[string]string{"Authorization": "Bearer " + s.svc}})
	got.has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	if cur := s.current(); cur.Version != 2 || s.ask().Answered {
		t.Errorf("a service token moved the settings to v%d or ended the ask %+v", cur.Version, s.ask())
	}
}

func TestAnApplyOverVersionsThatMovedOnSavesNothingEndsTheAskStaleAndSaysSo(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	moved := strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1)
	s.ben.call(put("", 2, moved)).has(t, http.StatusOK, `"version":3`)
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusOK, "The organisation settings changed first, so nothing was applied. Moved to Done.")
	if cur := s.current(); cur.Version != 3 || cur.Text != moved {
		t.Errorf("the settings are v%d %q, want ben's v3 untouched", cur.Version, cur.Text)
	}
	if a := s.ask(); a.Answer != domain.StaleAnswer {
		t.Errorf("the ask ended as %q, want %q", a.Answer, domain.StaleAnswer)
	}
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

// byID is the words under the element with id in the page r holds, empty when none has it.
func (r reply) byID(t *testing.T, id string) string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(r.body))
	if err != nil {
		t.Fatalf("the page does not parse: %v", err)
	}
	found := htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "id") == id })
	if len(found) != 1 {
		return ""
	}
	return htmlWords(found[0])
}

func TestAStaleApplyOnTheInboxSettlesTheCard(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	s.ben.call(put("", 2, strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1))).has(t, http.StatusOK, `"version":3`)
	got := s.decide(s.ana, domain.ApplyAnswer)
	got.has(t, http.StatusOK, "The organisation settings changed first, so nothing was applied. Moved to Done.")
	if line := got.byID(t, "row-ask-1"); !strings.Contains(line, "Gone stale: Open the files host") {
		t.Errorf("the card's row reads %q, want the settle line Gone stale: Open the files host", line)
	}
	if w, d := got.byID(t, "n-waiting"), got.byID(t, "n-done"); w != "0" || d != "1" {
		t.Errorf("the counts read %q waiting and %q done, want 0 and 1", w, d)
	}
	s.ana.call(get("", "/inbox?list=done")).has(t, http.StatusOK, "Gone stale: Open the files host", "Organisation settings")
}

// toastOf is the tone and the words of the one toast the answer r draws.
func (r reply) toastOf(t *testing.T) (tone, words string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(r.body))
	if err != nil {
		t.Fatalf("the answer does not parse: %v", err)
	}
	found := htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "class") == "os-toast" })
	if len(found) != 1 {
		t.Fatalf("the answer draws %d toasts, want one: %s", len(found), r.body)
	}
	return htmlAttr(found[0], "data-tone"), htmlWords(found[0])
}

func TestAStaleApplyOnTheInboxToastsWithTheWarningMark(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	s.ben.call(put("", 2, strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1))).has(t, http.StatusOK, `"version":3`)
	got := s.decide(s.ana, domain.ApplyAnswer)
	got.has(t, http.StatusOK)
	if tone, words := got.toastOf(t); tone != "warn" || !strings.Contains(words, "The organisation settings changed first, so nothing was applied. Moved to Done.") {
		t.Errorf("the toast is %q reading %q, want the warning mark and the stale words", tone, words)
	}
}

func TestAnApplyOnTheInboxToastsWithTheSuccessMark(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	got := s.decide(s.ana, domain.ApplyAnswer)
	got.has(t, http.StatusOK)
	if tone, words := got.toastOf(t); tone != "ok" || !strings.Contains(words, "Applied. Moved to Done.") {
		t.Errorf("the toast is %q reading %q, want the success mark and Applied", tone, words)
	}
}

func TestADropOfAProposalOfTheSettingsSavesNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, s.proposed)
	s.decide(s.ana, domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	if cur := s.current(); cur.Version != 2 {
		t.Errorf("a drop moved the settings to v%d", cur.Version)
	}
	if a := s.ask(); a.Answer != domain.DropAnswer {
		t.Errorf("the ask ended as %q", a.Answer)
	}
}

func TestAPortalThatKeepsTheSettingsRefusesNoProposalOfThemForHavingATask(t *testing.T) {
	t.Parallel()
	tied := domain.Ask{ID: 3, Task: "21", Kind: domain.AskPropose, Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 2, Text: "x"}}
	if err := (asks{settings: &settings.Service{}}).kindRefusal(tied); err != nil {
		t.Errorf("a settings proposal of task 21 is refused with %v", err)
	}
	if err := (asks{settings: &settings.Service{}}).kindRefusal(domain.Ask{ID: 3, Spec: tied.Spec}); err != nil {
		t.Errorf("a settings proposal with no task is refused with %v", err)
	}
	if err := (asks{}).kindRefusal(tied); !errors.Is(err, domain.ErrRefused) {
		t.Errorf("a portal with no settings decides a settings proposal: %v", err)
	}
}

func TestAnApplyOfATextTheChecksNowRefuseSavesNothingAndLeavesTheAskOpenWithTheProblems(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.propose(2, "rules: [broken\n")
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusConflict, "the organisation settings now refuse the proposed text")
	if cur := s.current(); cur.Version != 2 {
		t.Errorf("a refused text moved the settings to v%d", cur.Version)
	}
	if a := s.ask(); a.Answered {
		t.Errorf("the ask ended as %q, want it open", a.Answer)
	}
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1))
}
