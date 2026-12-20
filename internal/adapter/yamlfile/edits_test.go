package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// editsDoc is a saved task as the portal writes it, with comments and a block scalar.
const editsDoc = `# Weekly dependency check
name: dep-check
on:
  workflow_dispatch:
  schedule:
    - cron: 0 9 * * 1 # mondays
prompt: |
  Check the dependencies.
  Report what is old.
# what the run may reach
permissions:
  hosts:
    - a.example.com
harness: claude
`

func set(key, val string) domain.SpecEdit { return domain.SpecEdit{Key: key, Value: val} }

func remove(key string) domain.SpecEdit { return domain.SpecEdit{Key: key, Remove: true} }

func TestApplyEditsChangesOnlyTheKeysEditedAndKeepsEveryOtherLineAndComment(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edits []domain.SpecEdit
		from  string
		want  string
	}{
		"a scalar": {[]domain.SpecEdit{set("harness", "grok")}, editsDoc, strings.Replace(editsDoc, "harness: claude", "harness: grok", 1)},
		"a block scalar prompt": {
			[]domain.SpecEdit{set("prompt", "|\n  Check the dependencies.\n  Report what is old and what is unsafe.\n")},
			editsDoc,
			strings.Replace(editsDoc, "  Report what is old.\n", "  Report what is old and what is unsafe.\n", 1),
		},
		"a nested key": {
			[]domain.SpecEdit{set("permissions.hosts", "[a.example.com, b.example.com]")},
			editsDoc,
			strings.Replace(editsDoc, "  hosts:\n    - a.example.com\n", "  hosts: [a.example.com, b.example.com]\n", 1),
		},
		"a new key": {[]domain.SpecEdit{set("setup", "make setup")}, editsDoc, editsDoc + "setup: make setup\n"},
		"a new key under a missing parent": {
			[]domain.SpecEdit{set("permissions.forge", "{'.': [read]}")}, "name: a\nprompt: Go\n", "name: a\nprompt: Go\npermissions:\n  forge: {'.': [read]}\n",
		},
		"a removed key": {[]domain.SpecEdit{remove("harness")}, editsDoc, strings.Replace(editsDoc, "harness: claude\n", "", 1)},
		"a removed nested key": {
			[]domain.SpecEdit{remove("on.schedule")}, editsDoc, strings.Replace(editsDoc, "  schedule:\n    - cron: 0 9 * * 1 # mondays\n", "", 1),
		},
		"a key that is not there to remove": {[]domain.SpecEdit{remove("setup"), remove("on.pull_request.x")}, editsDoc, editsDoc},
		"edits in order":                    {[]domain.SpecEdit{set("harness", "grok"), remove("harness"), set("setup", "make")}, editsDoc, strings.Replace(editsDoc, "harness: claude\n", "", 1) + "setup: make\n"},
		"a document with no keys":           {[]domain.SpecEdit{set("hosts", "[a.example.com]")}, "", "hosts: [a.example.com]\n"},
	} {
		got, err := yamlfile.ApplyEdits([]byte(c.from), c.edits)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, c.want)
		}
	}
}

func TestApplyEditsRefusesAnEditItCannotApplyNamingItsKey(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit domain.SpecEdit
		says string
	}{
		"a path through a scalar":     {set("prompt.first", "x"), `"prompt" is not a mapping`},
		"a path through a list":       {set("permissions.hosts.0", "x"), `"permissions.hosts" is not a mapping`},
		"a value that is not YAML":    {set("permissions.hosts", "[a.example.com"), `edit "permissions.hosts"`},
		"a key with an empty segment": {set("on..schedule", "x"), `"on..schedule"`},
		"no key":                      {set("", "x"), "edit \"\""},
		"a value and remove":          {domain.SpecEdit{Key: "harness", Value: "grok", Remove: true}, `edit "harness" gives a value and remove`},
		"neither a value nor remove":  {domain.SpecEdit{Key: "harness"}, `edit "harness" gives neither`},
		"a value of only a comment":   {set("harness", "# nothing"), `edit "harness" gives neither`},
	} {
		got, err := yamlfile.ApplyEdits([]byte(editsDoc), []domain.SpecEdit{c.edit})
		if err == nil || !errors.Is(err, yamlfile.ErrInvalid) || !strings.Contains(err.Error(), c.says) || got != nil {
			t.Errorf("%s: got %q, error %v, want it to say %q", name, got, err, c.says)
		}
	}
}

func TestApplyEditsRefusesADocumentThatIsNotAMapping(t *testing.T) {
	t.Parallel()
	if _, err := yamlfile.ApplyEdits([]byte("- a\n- b\n"), []domain.SpecEdit{set("harness", "grok")}); !errors.Is(err, yamlfile.ErrInvalid) {
		t.Errorf("error %v, want invalid", err)
	}
}
