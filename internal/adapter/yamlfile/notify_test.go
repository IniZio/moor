package yamlfile_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestATaskSpecNamesWhereItsResultsAreTold(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "prompt: p", "notify: [slack]"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.NotifySink{domain.NotifySlack}; !slices.Equal(got.Notify, want) {
		t.Errorf("notify %v, want %v", got.Notify, want)
	}
}

func TestATaskSpecRefusesANotifySinkItDoesNotKnow(t *testing.T) {
	for _, c := range []struct {
		name, notify string
		line         int
		msg          string
	}{
		{"unknown sink", "notify: [email]", 5, `notify "email" is not one of slack`},
		{"text, not a list", "notify: slack", 5, "notify must be a list"},
		{"listed twice", "notify: [slack, slack]", 5, `notify "slack" is listed twice`},
	} {
		_, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "prompt: p", c.notify))
		var pe yamlfile.ParseErrors
		if !errors.As(err, &pe) || len(pe) == 0 {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if pe[0].Line != c.line || !strings.Contains(pe[0].Msg, c.msg) {
			t.Errorf("%s: got line %d %q, want line %d containing %q", c.name, pe[0].Line, pe[0].Msg, c.line, c.msg)
		}
	}
}

func TestARepoSpecNamesItsSlackChannel(t *testing.T) {
	s, err := yamlfile.ParseRepoSpec([]byte("slack: C0C9CHYMNTD\n"))
	if err != nil || s.Slack.Channel != "C0C9CHYMNTD" {
		t.Errorf("channel %q, %v; want C0C9CHYMNTD", s.Slack.Channel, err)
	}
	if _, err := yamlfile.ParseRepoSpec([]byte("slack: [a]\n")); err == nil || !strings.Contains(err.Error(), "slack must be text") {
		t.Errorf("a list as the channel: err = %v", err)
	}
}
