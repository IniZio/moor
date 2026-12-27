package main

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// proposes calls the person-side propose tool as bearer and gives what the model reads and whether it is an error.
func (s *settingsRig) proposes(bearer string, args map[string]any) (string, bool) {
	s.t.Helper()
	return toolText(s.t, s.do(personCall(bearer, "propose", args)))
}

func (s *settingsRig) asksOfNoTask() []domain.Ask {
	s.t.Helper()
	list, err := s.store().Asks(context.Background(), "")
	if err != nil {
		s.t.Fatal(err)
	}
	return list
}

func ruleEdit(value string) []map[string]any {
	return []map[string]any{{"key": "rules.shop-staging.graphql_mutations", "value": value}}
}

const proposedSettings = "Proposed a change to the organisation settings over v2. A person applies or drops it at /inbox?item=ask-1\n"

func TestAnEditOfTheSettingsIsKeptAsTheNewestTextWithOneLineAdded(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	if text, isErr := s.proposes(s.svc, map[string]any{"target": "settings", "note": filesNote, "edits": ruleEdit("[]")}); isErr || text != proposedSettings {
		t.Fatalf("error %v, %q, want %q", isErr, text, proposedSettings)
	}
	got := s.asksOfNoTask()
	if len(got) != 1 || got[0].Spec == nil || got[0].Spec.File != domain.SettingsDoc || got[0].Spec.Base != 2 || got[0].Kind != domain.AskPropose || got[0].From != domain.ServicePerson("nightly") {
		t.Fatalf("kept %+v, want one proposal of the settings over v2 from nightly", got)
	}
	v2 := s.current().Text
	if want := strings.Replace(v2, "    allow:\n", "    graphql_mutations: []\n    allow:\n", 1); got[0].Spec.Text == v2 || strings.Count(got[0].Spec.Text, "\n") != strings.Count(v2, "\n")+1 || !strings.Contains(got[0].Spec.Text, "graphql_mutations: []\n") {
		t.Errorf("the kept text is\n%s\nwant v2 and one more line, such as\n%s", got[0].Spec.Text, want)
	}
	if without := strings.Replace(got[0].Spec.Text, "    graphql_mutations: []\n", "", 1); without != v2 {
		t.Errorf("the kept text without its added line is\n%s\nwant v2\n%s", without, v2)
	}
}

func TestATextOfTheSettingsTypedWithOddSpacingIsKeptAsASaveRendersIt(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	typed := strings.Replace(s.proposed, "hosts: [files.example.com]", "hosts:   [  files.example.com  ]", 1)
	typed = strings.Replace(typed, "  files-host:", "  files-host:   # the files host", 1)
	if typed == s.proposed {
		t.Fatal("the typed text is the rendered one")
	}
	if text, isErr := s.proposes(s.svc, map[string]any{"target": "settings", "note": filesNote, "text": typed}); isErr || text != proposedSettings {
		t.Fatalf("error %v, %q, want %q", isErr, text, proposedSettings)
	}
	if got := s.asksOfNoTask(); len(got) != 1 || got[0].Spec.Text == typed || !strings.Contains(got[0].Spec.Text, "hosts: [files.example.com]") {
		t.Errorf("kept %+v, want the text as a save renders it, not as typed", got)
	}
}

func TestAProposalOfTheSettingsByTheToolIsAppliedAsTheKeptTextAndOnlyAPersonApplies(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	if _, isErr := s.proposes(s.svc, map[string]any{"target": "settings", "note": filesNote, "edits": ruleEdit("[]")}); isErr {
		t.Fatal("refused")
	}
	kept := s.asksOfNoTask()[0].Spec.Text
	got := s.do(req{method: http.MethodPost, path: "/inbox/asks/1/answer", form: url.Values{"pick": {domain.ApplyAnswer}}, headers: map[string]string{"Authorization": "Bearer " + s.svc}})
	got.has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	if cur := s.current(); cur.Version != 2 {
		t.Fatalf("a service token moved the settings to v%d", cur.Version)
	}
	s.ana.call(get("", "/inbox?item=ask-1")).has(t, http.StatusOK, "Apply to v3", "graphql_mutations: []")
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	cur, versions := s.current(), s.settingsVersions()
	if cur.Version != 3 || cur.Text != kept || versions[0].Text != kept || versions[0].Note != "Applied proposal #1: Open the files host" {
		t.Errorf("the settings are v%d %q with the note %q, want v3 holding exactly the kept text with the note of the ask", cur.Version, cur.Text, versions[0].Note)
	}
}

func TestAProposalByTheToolOverSettingsThatAPersonSavedAfterwardsEndsStaleAndSavesNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	if _, isErr := s.proposes(s.svc, map[string]any{"target": "settings", "note": filesNote, "edits": ruleEdit("[]")}); isErr {
		t.Fatal("refused")
	}
	moved := strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1)
	s.ben.call(put("", 2, moved)).has(t, http.StatusOK, `"version":3`)
	s.decide(s.ana, domain.ApplyAnswer).has(t, http.StatusOK, "The organisation settings changed first, so nothing was applied. Moved to Done.")
	if cur := s.current(); cur.Version != 3 || cur.Text != moved {
		t.Errorf("the settings are v%d %q, want ben's v3 untouched", cur.Version, cur.Text)
	}
	if a := s.asksOfNoTask()[0]; a.Answer != domain.StaleAnswer {
		t.Errorf("the ask ended as %q, want %q", a.Answer, domain.StaleAnswer)
	}
}

func TestTheSameCallOverNewerSettingsIsASecondProposalAndOverTheSameOneItIsTheFirst(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	args := map[string]any{"target": "settings", "note": filesNote, "edits": ruleEdit("[]")}
	for i := range 2 {
		if text, isErr := s.proposes(s.svc, args); isErr || text != proposedSettings {
			t.Fatalf("call %d: error %v, %q, want %q", i+1, isErr, text, proposedSettings)
		}
	}
	if got := s.asksOfNoTask(); len(got) != 1 {
		t.Fatalf("the same call twice kept %d asks, want 1", len(got))
	}
	moved := strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1)
	s.ben.call(put("", 2, moved)).has(t, http.StatusOK, `"version":3`)
	want := "Proposed a change to the organisation settings over v3. A person applies or drops it at /inbox?item=ask-2\n"
	if text, isErr := s.proposes(s.svc, args); isErr || text != want {
		t.Fatalf("over v3: error %v, %q, want %q", isErr, text, want)
	}
	if got := s.asksOfNoTask(); len(got) != 2 || got[1].Spec.Base != 3 || got[0].Key == got[1].Key {
		t.Errorf("kept %+v, want a second proposal over v3 under a second key", got)
	}
}

func TestAProposalThatEndedIsAnsweredWithItsNumberAndHowItEndedWhenTheSameCallComesAgain(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	args := map[string]any{"target": "settings", "note": filesNote, "edits": ruleEdit("[]")}
	if _, isErr := s.proposes(s.svc, args); isErr {
		t.Fatal("refused")
	}
	s.decide(s.ana, domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	want := "This change was proposed before as ask 1, which ended as Drop.\n"
	if text, isErr := s.proposes(s.svc, args); isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
	if got := s.asksOfNoTask(); len(got) != 1 {
		t.Errorf("the call again kept %d asks, want the one", len(got))
	}
}

func TestTheToolRefusesAProposalOfTheSettingsThatAPortalCheckRefusesInTheWordsOfTheCheck(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	secret := "credentials:\n  c:\n    value: sk-live-9f8e7d\nrules:\n  r:\n    hosts: [a.example]\n    credential: c\n    inject: {basic_user: x}\n    allow: \"*\"\n"
	hidden := s.current().Text + "# files host" + string(rune(0x202e)) + "\n"
	hiddenLine := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"edits that do not apply":         {map[string]any{"edits": []map[string]any{{"key": "rules.shop-staging.hosts", "value": "[unclosed"}}}, "the edits do not apply: invalid file: edit \"rules.shop-staging.hosts\": the value is not valid YAML: invalid file: line 1: did not find expected ',' or ']'\n"},
		"a text a check refuses":          {map[string]any{"text": "bogus: 1\n"}, "the organisation settings refuse the proposed text: line 1: unknown key \"bogus\" in the file, which has harness, session_days, experiments, held_out, protected_branches, preset_hosts, credentials, rules, allow, connections\n"},
		"a secret field":                  {map[string]any{"text": secret}, "the organisation settings refuse the proposed text: line 3: " + yamlfile.SecretRefusal + "\n"},
		"a character that does not print": {map[string]any{"text": hidden}, hiddenLineWords + strconv.Itoa(hiddenLine) + "\n"},
		"the same settings":               {map[string]any{"text": s.current().Text}, "the proposed organisation settings are the same as v2\n"},
	} {
		args := map[string]any{"target": "settings", "note": filesNote}
		for k, v := range c.args {
			args[k] = v
		}
		text, isErr := s.proposes(s.svc, args)
		if !isErr || text != c.want {
			t.Errorf("%s: error %v, got %q, want %q", name, isErr, text, c.want)
		}
	}
	if got := s.asksOfNoTask(); len(got) != 0 {
		t.Errorf("refused calls kept %d asks", len(got))
	}
}
