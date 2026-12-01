package yamlfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

func compile(t *testing.T, doc any) *jsonschema.Schema {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	j, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", j); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validates(t *testing.T, s *jsonschema.Schema, text string) error {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	return nil
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSchemaAcceptsExamples(t *testing.T) {
	cases := []struct {
		name, text string
		schema     any
		parse      func(string) error
	}{
		{"example settings", read(t, "example-settings.yaml"), SettingsSchema(), func(s string) error { _, _, err := ParseSettings([]byte(s)); return err }},
		{"example task spec", read(t, "example-task-spec.yaml"), TaskSpecSchema(), func(s string) error { _, err := ParseTaskSpec([]byte(s)); return err }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.parse(c.text); err != nil {
				t.Fatalf("the parser refuses its own example: %v", err)
			}
			if err := validates(t, compile(t, c.schema), c.text); err != nil {
				t.Fatalf("the schema refuses an example the parser reads: %v", err)
			}
		})
	}
}

func TestSchemaAndParserRefuseUnknownKey(t *testing.T) {
	settingsBad := read(t, "example-settings.yaml") + "\nprotected_branchs: [main]\n"
	specBad := read(t, "example-task-spec.yaml") + "\npromt: x\n"
	ruleBad := strings.Replace(read(t, "example-settings.yaml"), "    hosts: [registry.npmjs.org]\n", "    hosts: [registry.npmjs.org]\n    alow: x\n", 1)

	if _, _, err := ParseSettings([]byte(settingsBad)); err == nil {
		t.Error("the parser took an unknown settings key")
	}
	if _, _, err := ParseSettings([]byte(ruleBad)); err == nil {
		t.Error("the parser took an unknown rule key")
	}
	if _, err := ParseTaskSpec([]byte(specBad)); err == nil {
		t.Error("the parser took an unknown task spec key")
	}
	if validates(t, compile(t, SettingsSchema()), settingsBad) == nil {
		t.Error("the schema took an unknown settings key")
	}
	if validates(t, compile(t, SettingsSchema()), ruleBad) == nil {
		t.Error("the schema took an unknown rule key")
	}
	if validates(t, compile(t, TaskSpecSchema()), specBad) == nil {
		t.Error("the schema took an unknown task spec key")
	}
}

func keysOf(t *testing.T, doc any, path ...string) []string {
	t.Helper()
	raw, _ := json.Marshal(doc)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, p := range path {
		m = m[p].(map[string]any)
	}
	var out []string
	for k := range m["properties"].(map[string]any) {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func sortedWithout(keys []string, drop ...string) []string {
	out := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return slices.Contains(drop, k) })
	slices.Sort(out)
	return out
}

func TestSchemaKeysMatchParserKeys(t *testing.T) {
	cases := []struct {
		name      string
		got, want []string
	}{
		{"settings", keysOf(t, SettingsSchema()), sortedWithout(settingsKeys, "allow", "connections")},
		{"rule", keysOf(t, SettingsSchema(), "properties", "rules", "additionalProperties"), sortedWithout(ruleKeys)},
		{"task spec", keysOf(t, TaskSpecSchema()), sortedWithout(specKeys)},
	}
	for _, c := range cases {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: schema has %v, parser has %v", c.name, c.got, c.want)
		}
	}
}
