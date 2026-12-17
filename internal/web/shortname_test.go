package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestOneShortNameFormNamesAPersonEverywhere(t *testing.T) {
	t.Parallel()
	n := personNames{"github.com/7": "Zed"}
	started := domain.Task{StartedBy: "mia@example.com"}
	forge := domain.Task{StartedBy: "github.com/7"}
	for name, got := range map[string]string{
		"run facts":       startedBy(started, n),
		"task list":       whoOf(started, n),
		"forge run facts": startedBy(forge, n),
		"forge task list": whoOf(forge, n),
		"greeting":        firstName(page{Person: "mia@example.com", Name: "Mia Chen"}),
	} {
		want := "mia"
		if strings.HasPrefix(name, "forge") {
			want = "Zed"
		}
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestAGreetingKeepsTheCaseOfTheNameBeforeTheAt(t *testing.T) {
	t.Parallel()
	for person, want := range map[string]string{"Mia@example.com": "Mia", "mia": "mia", "mia@example.com": "mia"} {
		if got := firstName(page{Person: person}); got != want {
			t.Errorf("firstName(%q) = %q, want %q", person, got, want)
		}
	}
}

func TestAnAgentKeyRowSaysWhichAgentCallsWhichHost(t *testing.T) {
	t.Parallel()
	host := domain.HostPort{Host: "api.anthropic.com", Port: domain.DefaultPort}
	got := usedFor(domain.AgentKey{Connection: "anthropic", Hosts: []domain.HostPort{host}, Harnesses: []string{"claude"}})
	if want := "claude · api.anthropic.com"; got != want {
		t.Errorf("usedFor = %q, want %q", got, want)
	}
}

func TestARefusalToastOffHomeNeverTimesOut(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	if err := keyRefusedResponse(&domain.MissingKeyError{Agent: "claude", Key: "anthropic"}, false).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, `data-timeout="0"`) || !strings.Contains(got, "Set your anthropic key") {
		t.Errorf("the toast times out or lacks its link: %s", got)
	}
}
