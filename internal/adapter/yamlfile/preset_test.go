package yamlfile_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestPresetHostsAreNilWhenAbsentAndEmptyWhenListedEmpty(t *testing.T) {
	cases := map[string]struct {
		doc  []byte
		want []domain.HostGroup
	}{
		"absent":     {yml("repositories: []"), nil},
		"empty list": {yml("preset_hosts: []"), []domain.HostGroup{}},
		"a list":     {yml("preset_hosts:", "  - npm", "  - debian"), []domain.HostGroup{"npm", "debian"}},
	}
	for name, c := range cases {
		doc, _, err := yamlfile.ParseSettings(c.doc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := doc.Settings().PresetHosts; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, want %#v", name, got, c.want)
		}
	}
}

func TestPresetHostsSurviveARenderOfTypedSettings(t *testing.T) {
	for name, list := range map[string][]domain.HostGroup{"absent": nil, "off": {}, "a list": {"npm", "ghcr"}} {
		out, err := yamlfile.RenderSettings(domain.Settings{PresetHosts: list})
		if err != nil {
			t.Fatal(err)
		}
		again, _, err := yamlfile.ParseSettings(out)
		if err != nil || !reflect.DeepEqual(again.Settings().PresetHosts, list) {
			t.Errorf("%s: %v, %#v from:\n%s", name, err, again.Settings().PresetHosts, out)
		}
	}
}

func TestEachBadPresetGroupNamesItsLineAndTheGroupsToPickFrom(t *testing.T) {
	cases := []struct {
		name string
		doc  []byte
		line int
		msg  string
	}{
		{"a wrong name", yml("repositories: []", "preset_hosts:", "  - npm", "  - npmjs"), 4, `preset host group "npmjs" is not one of npm, pypi`},
		{"listed twice", yml("preset_hosts:", "  - npm", "  - npm"), 3, "listed twice"},
		{"not text", yml("preset_hosts:", "  - 12"), 2, "must be text"},
		{"not a list", yml("preset_hosts: npm"), 1, "must be a list"},
		{"null", yml("preset_hosts:"), 1, "must be a list"},
	}
	for _, c := range cases {
		_, _, err := yamlfile.ParseSettings(c.doc)
		var lines yamlfile.ParseErrors
		if !errors.As(err, &lines) || lines[0].Line != c.line || !strings.Contains(lines[0].Msg, c.msg) {
			t.Errorf("%s: %v, want line %d naming %q", c.name, err, c.line, c.msg)
		}
	}
}
