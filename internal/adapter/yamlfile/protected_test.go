package yamlfile_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestProtectedBranchesAreNilWhenAbsentAndEmptyWhenListedEmpty(t *testing.T) {
	cases := map[string]struct {
		doc  []byte
		want []domain.BranchPattern
	}{
		"absent":     {yml("repositories: []"), nil},
		"empty list": {yml("protected_branches: []"), []domain.BranchPattern{}},
		"a list":     {yml("protected_branches:", "  - main", "  - release/**", "  - Hotfix-*"), []domain.BranchPattern{"main", "release/**", "Hotfix-*"}},
	}
	for name, c := range cases {
		doc, _, err := yamlfile.ParseSettings(c.doc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := doc.Settings().ProtectedBranches; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, want %#v", name, got, c.want)
		}
	}
}

func TestProtectedBranchesSurviveARenderOfTypedSettings(t *testing.T) {
	for name, list := range map[string][]domain.BranchPattern{"absent": nil, "empty": {}, "a list": {"main", "release/**"}} {
		out, err := yamlfile.RenderSettings(domain.Settings{ProtectedBranches: list})
		if err != nil {
			t.Fatal(err)
		}
		again, _, err := yamlfile.ParseSettings(out)
		if err != nil || !reflect.DeepEqual(again.Settings().ProtectedBranches, list) {
			t.Errorf("%s: %v, %#v from:\n%s", name, err, again.Settings().ProtectedBranches, out)
		}
	}
}

func TestEachBadProtectedBranchNamesItsLine(t *testing.T) {
	cases := []struct {
		name string
		doc  []byte
		line int
		msg  string
	}{
		{"a space", yml("repositories: []", "protected_branches:", "  - main", "  - \"my branch\""), 4, "my branch"},
		{"a bracket", yml("protected_branches: [\"feature/[ab]\"]"), 1, "feature/[ab]"},
		{"a full ref", yml("protected_branches:", "  - refs/heads/main"), 2, "without refs/heads/"},
		{"a partial double star", yml("protected_branches:", "  - rel**"), 2, "rel**"},
		{"listed twice", yml("protected_branches:", "  - main", "  - MAIN"), 3, "listed twice"},
		{"not text", yml("protected_branches:", "  - 12"), 2, "must be text"},
		{"not a list", yml("protected_branches: main"), 1, "must be a list"},
		{"null", yml("protected_branches:"), 1, "must be a list"},
	}
	for _, c := range cases {
		_, _, err := yamlfile.ParseSettings(c.doc)
		var lines yamlfile.ParseErrors
		if !errors.As(err, &lines) || lines[0].Line != c.line || !strings.Contains(lines[0].Msg, c.msg) {
			t.Errorf("%s: %v, want line %d naming %q", c.name, err, c.line, c.msg)
		}
	}
}
