package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheSlackKeyIsTheChannelAloneOrAMappingOfChannelAndDefault(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       domain.SlackKey
	}{
		{"text", "slack: \"#dev\"\n", domain.SlackKey{Channel: "#dev"}},
		{"a channel id", "slack: C0C9CHYMNTD\n", domain.SlackKey{Channel: "C0C9CHYMNTD"}},
		{"mapping marked default", "slack: {channel: \"#dev\", default: true}\n", domain.SlackKey{Channel: "#dev", Default: true}},
		{"block mapping marked default", "slack:\n  channel: \"#dev\"\n  default: true\n", domain.SlackKey{Channel: "#dev", Default: true}},
		{"mapping with no default", "slack: {channel: \"#dev\"}\n", domain.SlackKey{Channel: "#dev"}},
		{"mapping with default false", "slack: {channel: \"#dev\", default: false}\n", domain.SlackKey{Channel: "#dev"}},
		{"no key", "setup: make setup\n", domain.SlackKey{}},
	} {
		got, err := yamlfile.ParseRepoSpec([]byte(c.text))
		if err != nil || got.Slack != c.want {
			t.Errorf("%s: slack %+v, %v; want %+v", c.name, got.Slack, err, c.want)
		}
	}
}

func TestTheSlackKeyRefusesWhatItDoesNotTake(t *testing.T) {
	for _, c := range []struct {
		name, text string
		line       int
		msg        string
	}{
		{"an unknown key", "slack: {channel: \"#dev\", primary: true}\n", 1, `unknown key "primary" in slack, which has channel, default`},
		{"a list", "slack: [a]\n", 1, "slack must be text"},
		{"a channel that is not text", "slack: {channel: 7}\n", 1, "slack channel must be text"},
		{"a default that is not true or false", "slack: {channel: \"#dev\", default: yes please}\n", 1, "slack default must be true or false"},
		{"a mapping with no channel", "slack: {default: true}\n", 1, `missing required key "channel"`},
		{"a key said twice", "slack: {channel: a, channel: b}\n", 1, `key "channel" is repeated in slack`},
	} {
		_, err := yamlfile.ParseRepoSpec([]byte(c.text))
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

// A person's own lines come back as they wrote them: an edit that sets the key writes the mapping on one line, and a
// stored spec read back without its secret value keeps the form of the slack key, text or mapping.
func TestTheSlackKeyComesBackInTheFormThePersonWroteIt(t *testing.T) {
	edited, err := yamlfile.EditRepoSpec([]byte("setup: make setup\nslack: \"#dev\"\n"), []domain.SpecEdit{{Key: "slack", Value: `{channel: "#dev", default: true}`}})
	if want := "setup: make setup\nslack: {channel: \"#dev\", default: true}\n"; err != nil || string(edited) != want {
		t.Fatalf("edited %q, %v; want %q", edited, err, want)
	}
	for _, in := range []string{
		"slack: \"#dev\"\n",
		"slack: {channel: \"#dev\", default: true}\n",
		"slack:\n  channel: \"#dev\"\n  default: false\n",
	} {
		text := "secrets:\n  quay:\n    hosts: [quay.io]\n    send: {basic_user: u}\n    allow: [\"GET /**\"]\n    secret: stored\n" + in
		_, out, err := yamlfile.ReadRepoSpec([]byte(text))
		if err != nil || !strings.HasSuffix(string(out), in) || strings.Contains(string(out), "stored") {
			t.Errorf("read back %q, %v; want it to end with %q and drop the secret", out, err, in)
		}
	}
}
