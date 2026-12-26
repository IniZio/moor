package yamlfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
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
		{"example settings", read(t, "example-settings.yaml"), SettingsSchema(), func(s string) error { _, err := ParseSettings([]byte(s)); return err }},
		{"example task spec", read(t, "example-task-spec.yaml"), TaskSpecSchema(), func(s string) error { _, err := ParseTaskSpec([]byte(s)); return err }},
		{"example repo spec", read(t, "example-repo-spec.yaml"), RepoSpecSchema(), func(s string) error { _, err := ParseRepoSpec([]byte(s)); return err }},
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

func TestSchemaAcceptsForgeActionsPerRepository(t *testing.T) {
	text := read(t, "example-task-spec.yaml") + "permissions:\n  forge:\n    \".\": [read]\n    oursky/os-agent: [read, push]\n"
	if _, err := ParseTaskSpec([]byte(text)); err != nil {
		t.Fatalf("the parser refuses it: %v", err)
	}
	if err := validates(t, compile(t, TaskSpecSchema()), text); err != nil {
		t.Fatalf("the schema refuses what the parser reads: %v", err)
	}
	if validates(t, compile(t, TaskSpecSchema()), strings.Replace(text, "[read, push]", "[read, deploy]", 1)) == nil {
		t.Error("the schema took an action there is not")
	}
}

func TestSchemaAndParserRefuseUnknownKey(t *testing.T) {
	settingsBad := read(t, "example-settings.yaml") + "\nprotected_branchs: [main]\n"
	specBad := read(t, "example-task-spec.yaml") + "\npromt: x\n"
	repoBad := read(t, "example-repo-spec.yaml") + "\nservices: {}\n"
	ruleBad := strings.Replace(read(t, "example-settings.yaml"), "    hosts: [registry.npmjs.org]\n", "    hosts: [registry.npmjs.org]\n    alow: x\n", 1)

	if _, err := ParseSettings([]byte(settingsBad)); err == nil {
		t.Error("the parser took an unknown settings key")
	}
	if _, err := ParseSettings([]byte(ruleBad)); err == nil {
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
	if _, err := ParseRepoSpec([]byte(repoBad)); err == nil {
		t.Error("the parser took an unknown repo spec key")
	}
	if validates(t, compile(t, RepoSpecSchema()), repoBad) == nil {
		t.Error("the schema took an unknown repo spec key")
	}
}

// probe is a place in a document that takes only some keys. at walks the example to it, schema walks the JSON Schema
// to it: a name is a key, "*" is any key of a map and "[]" is an item of a list.
type probe struct {
	name   string
	at     []any
	schema []string
	drop   []string
}

// parserKeys puts a key the parser cannot know at the place, and reads the keys the parser says that place has.
func parserKeys(t *testing.T, example string, p probe, parse func([]byte) error) (keys []string, probed string) {
	t.Helper()
	var doc any
	if err := yaml.Unmarshal([]byte(example), &doc); err != nil {
		t.Fatal(err)
	}
	at := doc
	for _, step := range p.at {
		switch s := step.(type) {
		case string:
			at = at.(map[string]any)[s]
		case int:
			at = at.([]any)[s]
		}
	}
	at.(map[string]any)["zz_probe"] = true
	raw, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	err = parse(raw)
	if err == nil {
		t.Fatalf("%s: the parser took an unknown key", p.name)
	}
	m := regexp.MustCompile(`unknown key "zz_probe" in [^,]*, which has ([a-z_-]+(?:, [a-z_-]+)*)`).FindStringSubmatch(err.Error())
	if m == nil {
		t.Fatalf("%s: the parser did not name its keys: %v", p.name, err)
	}
	keys = strings.Split(m[1], ", ")
	slices.Sort(keys)
	return keys, string(raw)
}

func sortedWithout(keys []string, drop ...string) []string {
	out := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return slices.Contains(drop, k) })
	slices.Sort(out)
	return out
}

// alternatives is a schema node and the branches of its oneOf and anyOf, all the way down.
func alternatives(n map[string]any) []map[string]any {
	out := []map[string]any{n}
	for _, k := range []string{"oneOf", "anyOf"} {
		list, _ := n[k].([]any)
		for _, b := range list {
			out = append(out, alternatives(b.(map[string]any))...)
		}
	}
	return out
}

// schemaBelow is the schema nodes one step below nodes: a property, any value of a map, or an item of a list.
func schemaBelow(nodes []map[string]any, step string) []map[string]any {
	var next []map[string]any
	for _, n := range nodes {
		for _, a := range alternatives(n) {
			var c any
			switch step {
			case "*":
				c = a["additionalProperties"]
			case "[]":
				c = a["items"]
			default:
				props, _ := a["properties"].(map[string]any)
				c = props[step]
			}
			if m, ok := c.(map[string]any); ok {
				next = append(next, m)
			}
		}
	}
	return next
}

func schemaKeys(t *testing.T, doc any, p probe) []string {
	t.Helper()
	raw, _ := json.Marshal(doc)
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	nodes := []map[string]any{root}
	for _, step := range p.schema {
		nodes = schemaBelow(nodes, step)
	}
	return propertyKeys(nodes)
}

func propertyKeys(nodes []map[string]any) []string {
	var out []string
	for _, n := range nodes {
		for _, a := range alternatives(n) {
			props, _ := a["properties"].(map[string]any)
			for k := range props {
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// TestSchemaKeysMatchParserKeys asks the parser, at every place its documents nest, which keys it takes, and holds the
// schema to the same list, and to refusing a key outside it.
func TestSchemaKeysMatchParserKeys(t *testing.T) {
	settings := read(t, "example-settings.yaml")
	spec := read(t, "example-task-spec.yaml")
	parseSettings := func(b []byte) error { _, err := ParseSettings(b); return err }
	parseSpec := func(b []byte) error { _, err := ParseTaskSpec(b); return err }
	repo := read(t, "example-repo-spec.yaml")
	parseRepo := func(b []byte) error { _, err := ParseRepoSpec(b); return err }
	cases := []struct {
		example string
		doc     any
		parse   func([]byte) error
		probes  []probe
	}{
		{settings, SettingsSchema(), parseSettings, []probe{
			{"settings", nil, nil, []string{"allow", "connections"}},
			{"credential", []any{"credentials", "github"}, []string{"credentials", "*"}, []string{"value"}},
			{"github_app", []any{"credentials", "github", "github_app"}, []string{"credentials", "*", "github_app"}, []string{"private_key", "webhook_secret"}},
			{"rule", []any{"rules", "npm"}, []string{"rules", "*"}, nil},
			{"inject", []any{"rules", "github-api", "inject"}, []string{"rules", "*", "inject"}, nil},
		}},
		{repo, RepoSpecSchema(), parseRepo, []probe{
			{"repo spec", nil, nil, nil},
			{"repo secret", []any{"secrets", "quay"}, []string{"secrets", "*"}, []string{"secret"}},
			{"prompts", []any{"prompts"}, []string{"prompts"}, nil},
			{"prompts permissions", []any{"prompts", "permissions"}, []string{"prompts", "permissions"}, nil},
		}},
		{spec, TaskSpecSchema(), parseSpec, []probe{
			{"task spec", nil, nil, nil},
			{"concurrency", []any{"concurrency"}, []string{"concurrency"}, nil},
			{"on", []any{"on"}, []string{"on"}, nil},
			{"pull_request", []any{"on", "pull_request"}, []string{"on", "pull_request"}, nil},
			{"schedule entry", []any{"on", "schedule", 0}, []string{"on", "schedule", "[]"}, nil},
			{"workflow_dispatch", []any{"on", "workflow_dispatch"}, []string{"on", "workflow_dispatch"}, nil},
			{"input", []any{"on", "workflow_dispatch", "inputs", "focus"}, []string{"on", "workflow_dispatch", "inputs", "*"}, nil},
			{"output", []any{"outputs", "cases"}, []string{"outputs", "*"}, nil},
			{"column", []any{"outputs", "cases", "columns", "case"}, []string{"outputs", "*", "columns", "*"}, nil},
			{"check", []any{"check"}, []string{"check"}, nil},
		}},
	}
	for _, c := range cases {
		for _, p := range c.probes {
			t.Run(p.name, func(t *testing.T) { holdSchemaToParser(t, c.example, c.doc, c.parse, p) })
		}
	}
}

func holdSchemaToParser(t *testing.T, example string, doc any, parse func([]byte) error, p probe) {
	t.Helper()
	keys, probed := parserKeys(t, example, p, parse)
	want := sortedWithout(keys, p.drop...)
	if validates(t, compile(t, doc), probed) == nil {
		t.Error("the schema took a key the parser refuses")
	}
	if got := schemaKeys(t, doc, p); !slices.Equal(got, want) {
		t.Errorf("schema has %v, parser has %v", got, want)
	}
}

// TestSchemaAndParserAgreeOnOutputs holds the editor to the parser on the shapes it can tell: where one refuses, so
// does the other, and the types the hints offer are the types the parser reads.
func TestSchemaAndParserAgreeOnOutputs(t *testing.T) {
	base := "name: a\non:\n  workflow_dispatch:\nprompt: p\n"
	table := base + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: text\n"
	bothRefuse(t, []outputsCase{
		{"outputs lists none", base + "outputs: {}\n"},
		{"an output type there is not", base + "outputs:\n  report: {type: sheet}\n"},
		{"an output with no type", base + "outputs:\n  report: {}\n"},
		{"an unknown output key", base + "outputs:\n  report: {type: page, shape: wide}\n"},
		{"a column type there is not", strings.Replace(table, "type: text", "type: image", 1)},
		{"an unknown column key", table + "        width: 4\n"},
		{"a flag that is text", table + "        unique: sure\n"},
		{"an outcome there is not", strings.Replace(table, "type: text", "type: choice\n        of: {Pass: good}", 1)},
		{"required_when names two", table + "        required_when: {r: Pass, s: Fail}\n"},
		{"check with no from", base + "outputs:\n  report: {type: page}\ncheck: {}\n"},
		{"check from is a list", base + "outputs:\n  report: {type: page}\ncheck:\n  from: [a]\n"},
	})
	bothTake(t, []outputsCase{
		{"a file", base + "outputs:\n  data: {type: file}\n"},
		{"a record", base + "outputs:\n  run:\n    type: record\n    columns:\n      a: {type: number, required: true}\n"},
		{"one required_when word", strings.Replace(table, "type: text", "type: choice\n        of: {Pass: pass}\n      b: {type: text, required_when: {a: Pass}}", 1)},
	})
}

type outputsCase struct{ name, text string }

// bothRefuse runs each case as a subtest that the parser and the schema both refuse it.
func bothRefuse(t *testing.T, cases []outputsCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseTaskSpec([]byte(c.text)); err == nil {
				t.Error("the parser took it")
			}
			if validates(t, compile(t, TaskSpecSchema()), c.text) == nil {
				t.Error("the schema took it")
			}
		})
	}
}

// bothTake runs each case as a subtest that the parser and the schema both take it.
func bothTake(t *testing.T, cases []outputsCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseTaskSpec([]byte(c.text)); err != nil {
				t.Errorf("the parser refuses it: %v", err)
			}
			if err := validates(t, compile(t, TaskSpecSchema()), c.text); err != nil {
				t.Errorf("the schema refuses it: %v", err)
			}
		})
	}
}

// enumAt is the sorted enum values of the schema nodes at path below root.
func enumAt(root map[string]any, path ...string) []string {
	nodes := schemaBelow([]map[string]any{root}, path[0])
	for _, step := range path[1:] {
		nodes = schemaBelow(nodes, step)
	}
	var out []string
	for _, n := range nodes {
		list, _ := n["enum"].([]any)
		for _, v := range list {
			out = append(out, v.(string))
		}
	}
	slices.Sort(out)
	return out
}

// TestTheEditorOffersTheTypesTheDomainReads: each type in the schema's enum is read by the parser, and each type the
// domain has is in the enum.
func TestTheEditorOffersTheTypesTheDomainReads(t *testing.T) {
	raw, _ := json.Marshal(TaskSpecSchema())
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	wantOutput := []string{string(domain.OutputPage), string(domain.OutputFile), string(domain.OutputTable), string(domain.OutputRecord)}
	slices.Sort(wantOutput)
	if got := enumAt(root, "outputs", "*", "type"); !slices.Equal(got, wantOutput) {
		t.Errorf("the editor offers the output types %v, the domain has %v", got, wantOutput)
	}
	wantColumn := []string{string(domain.ColumnText), string(domain.ColumnNumber), string(domain.ColumnDate), string(domain.ColumnChoice), string(domain.ColumnFiles), string(domain.ColumnLink)}
	slices.Sort(wantColumn)
	if got := enumAt(root, "outputs", "*", "columns", "*", "type"); !slices.Equal(got, wantColumn) {
		t.Errorf("the editor offers the column types %v, the domain has %v", got, wantColumn)
	}
	for _, ct := range wantColumn {
		parserReadsColumnType(t, ct)
	}
}

// parserReadsColumnType checks that a table whose one column has type ct is a spec the parser takes.
func parserReadsColumnType(t *testing.T, ct string) {
	t.Helper()
	extra := ""
	if ct == "choice" {
		extra = "        of: {Pass: pass}\n"
	}
	text := "name: a\non:\n  workflow_dispatch:\nprompt: p\noutputs:\n  t:\n    type: table\n    columns:\n      c:\n        type: " + ct + "\n" + extra
	if _, err := ParseTaskSpec([]byte(text)); err != nil {
		t.Errorf("the editor offers the column type %s, which the parser refuses: %v", ct, err)
	}
}
