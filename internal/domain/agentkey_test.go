package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func rule(name, host, credential string) domain.Rule {
	return domain.Rule{Name: name, Hosts: []domain.HostPort{{Host: domain.HostPattern(host), Port: domain.DefaultPort}}, Credential: credential}
}

func TestAHarnessNeedsTheCredentialOfTheModelRuleOverTheHostItCalls(t *testing.T) {
	t.Parallel()
	s := domain.Settings{Rules: []domain.Rule{
		rule("stripe", "api.stripe.com", "stripe"),
		rule("anthropic", "api.anthropic.com", "anthropic"),
		rule("cursor", "api2.cursor.sh", "grok"),
	}}
	for harness, want := range map[string]string{"claude": "anthropic", "grok": "grok", "standin": "", "nobody": ""} {
		got, ok := s.HarnessKey(harness)
		if got != want || ok != (want != "") {
			t.Errorf("%s needs %q, %v; want %q", harness, got, ok, want)
		}
	}
}

func TestOnlyATaskAPersonStartedUsesTheirOwnKey(t *testing.T) {
	t.Parallel()
	run := domain.Task{StartedBy: "mia@example.com", Spec: &domain.Spec{Name: "audit", File: "x"}, Event: &domain.Event{Source: "github"}}
	for name, c := range map[string]struct {
		task domain.Task
		want domain.Person
	}{
		"a prompt":        {domain.Task{StartedBy: "mia@example.com"}, "mia@example.com"},
		"a Run by hand":   {run, "mia@example.com"},
		"a forge account": {domain.Task{StartedBy: "github.com/1234"}, "github.com/1234"},
		"a GitHub event":  {domain.Task{StartedBy: domain.EventPerson("github")}, ""},
		"a schedule":      {domain.Task{StartedBy: domain.EventPerson("schedule")}, ""},
		"a service token": {domain.Task{StartedBy: domain.ServicePerson("nightly")}, ""},
		"a Prepare task":  {domain.Task{StartedBy: "mia@example.com", Prepare: &domain.Prepare{}}, ""},
	} {
		got, ok := c.task.KeyHolder()
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: holder %q %v, want %q", name, got, ok, c.want)
		}
	}
}

func TestAMissingKeyNamesTheAgentAndTheKey(t *testing.T) {
	t.Parallel()
	for err, want := range map[*domain.MissingKeyError]string{
		{Agent: "claude", Key: "anthropic"}: "claude needs your own anthropic key",
		{Agent: "grok", Key: "grok"}:        "grok needs your own key",
	} {
		if got := err.Need(); got != want {
			t.Errorf("%+v says %q, want %q", err, got, want)
		}
	}
}

func TestAHarnessWhoseHostHasNoRuleNeedsNoKey(t *testing.T) {
	t.Parallel()
	s := domain.Settings{Rules: []domain.Rule{rule("anthropic", "api.anthropic.com", "anthropic")}}
	if got, ok := s.HarnessKey("grok"); ok {
		t.Errorf("grok needs %q under settings with no rule for its host", got)
	}
	if got, ok := (domain.Settings{Rules: []domain.Rule{rule("cursor", "api2.cursor.sh", "")}}).HarnessKey("grok"); ok {
		t.Errorf("grok needs %q from a rule that names no credential", got)
	}
}

func TestAgentKeysAreTheModelRulesCredentialsWithTheHarnessesThatNeedThem(t *testing.T) {
	t.Parallel()
	s := domain.Settings{Rules: []domain.Rule{
		rule("stripe", "api.stripe.com", "stripe"),
		rule("openai", "api.openai.com", "openai"),
		rule("anthropic", "api.anthropic.com", "anthropic"),
		rule("anthropic-again", "api.anthropic.com", "anthropic"),
	}}
	want := []domain.AgentKey{
		{Connection: "openai", Hosts: s.Rules[1].Hosts},
		{Connection: "anthropic", Hosts: s.Rules[2].Hosts, Harnesses: []string{"claude"}},
	}
	if got := s.AgentKeys(); !reflect.DeepEqual(got, want) {
		t.Errorf("agent keys %+v, want %+v", got, want)
	}
	if _, ok := s.AgentKey("stripe"); ok {
		t.Error("stripe, a key no model rule names, is an agent key")
	}
}
