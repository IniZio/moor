package yamlfile

import (
	"strings"
	"testing"
)

func TestTheSchemaAndTheParserAgreeOnPushRules(t *testing.T) {
	head := []string{"name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:"}
	spec := func(lines ...string) string {
		return strings.Join(append(append(append([]string{}, head...), lines...), "prompt: p"), "\n") + "\n"
	}
	cases := []struct {
		name string
		text string
		ok   bool
	}{
		{"a rule", spec("    oursky/os-agent:", "      - read", "      - push: {branches: [main], paths: [\"docs/**\"]}"), true},
		{"a rule without paths", spec("    oursky/os-agent:", "      - push: {branches: [main]}"), true},
		{"plain push beside a rule", spec("    oursky/os-agent:", "      - push", "      - push: {branches: [a, b]}"), true},
		{"the old key", spec("    oursky/os-agent: [read, push]", "  push_default:", "    oursky/os-agent: [\"docs/**\"]"), true},
		{"no branches key", spec("    oursky/os-agent:", "      - push: {paths: [\"docs/**\"]}"), false},
		{"empty branches", spec("    oursky/os-agent:", "      - push: {branches: []}"), false},
		{"empty branch name", spec("    oursky/os-agent:", "      - push: {branches: [\"\"]}"), false},
		{"an unknown key in the rule", spec("    oursky/os-agent:", "      - push: {branches: [main], path: [x]}"), false},
		{"paths as text", spec("    oursky/os-agent:", "      - push: {branches: [main], paths: docs}"), false},
		{"another action with a body", spec("    oursky/os-agent:", "      - read: {branches: [main]}"), false},
		{"two keys in one item", spec("    oursky/os-agent:", "      - {push: {branches: [main]}, label: {}}"), false},
		{"an unknown action", spec("    oursky/os-agent: [read, merge]"), false},
	}
	schema := compile(t, TaskSpecSchema())
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, perr := ParseTaskSpec([]byte(c.text))
			serr := validates(t, schema, c.text)
			if (perr == nil) != c.ok {
				t.Fatalf("parser: %v, want accepted=%v", perr, c.ok)
			}
			if (serr == nil) != c.ok {
				t.Fatalf("schema: %v, want accepted=%v", serr, c.ok)
			}
		})
	}
}
