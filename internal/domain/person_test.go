package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestCutoverMovesWhatTheProxyNamedAndKeepsEveryOtherShape(t *testing.T) {
	owner := domain.Person("github.com/1001")
	cases := map[domain.Person]domain.Person{
		"mia@example.com,1001": owner,
		"mia@example.com":      owner,
		"Mia":                  owner,
		"agent":                "service:agent",
		"service:agent":        "service:agent",
		"event:github":         "event:github",
		"seed":                 "seed",
		"github.com/2002":      "github.com/2002",
		"127.0.0.1:4430/7":     "127.0.0.1:4430/7",
		"":                     "",
	}
	for old, want := range cases {
		got := old.Cutover(owner)
		if got != want {
			t.Errorf("%q moved to %q, want %q", old, got, want)
		}
		if again := got.Cutover(owner); again != got {
			t.Errorf("%q moved again to %q", got, again)
		}
	}
}

func TestEmailCutoverKeepsTheEmailTheProxyNamedAndEveryOtherShape(t *testing.T) {
	cases := map[domain.Person]domain.Person{
		"mia@example.com,1001": "mia@example.com",
		"mia@example.com":      "mia@example.com",
		"Mia":                  "Mia",
		"agent":                "service:agent",
		"service:agent":        "service:agent",
		"event:github":         "event:github",
		"github.com/2002":      "github.com/2002",
		"":                     "",
	}
	for old, want := range cases {
		got := old.EmailCutover()
		if got != want {
			t.Errorf("%q moved to %q, want %q", old, got, want)
		}
		if again := got.EmailCutover(); again != got {
			t.Errorf("%q moved again to %q", got, again)
		}
	}
}

func TestAPersonKeyNamesItsAccountAndOthersDoNot(t *testing.T) {
	if host, id, ok := domain.Person("github.com/1001").Forge(); !ok || host != "github.com" || id != "1001" {
		t.Errorf("github.com/1001 read as %q %q %v", host, id, ok)
	}
	for _, p := range []domain.Person{"mia@example.com,1001", "a/b/1", "github.com/mia", "/1", "agent", "service:agent", "event:x/1"} {
		if _, _, ok := p.Forge(); ok {
			t.Errorf("%q read as a forge account", p)
		}
	}
	if src, ok := domain.EventPerson("schedule").Event(); !ok || src != "schedule" {
		t.Errorf("event person read as %q %v", src, ok)
	}
	if name, ok := domain.ServicePerson("agent").Service(); !ok || name != "agent" {
		t.Errorf("service person read as %q %v", name, ok)
	}
}
