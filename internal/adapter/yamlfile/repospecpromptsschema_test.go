package yamlfile

import (
	"encoding/json"
	"strings"
	"testing"
)

// The editor refuses what the parser refuses, so a person is told before the save.
func TestTheRepoSpecSchemaNamesOnlyDotUnderPromptsForge(t *testing.T) {
	schema := compile(t, RepoSpecSchema())
	base := "prompts:\n  permissions:\n    forge:\n      \".\": [read]\n"
	if err := validates(t, schema, base); err != nil {
		t.Fatalf("the schema refuses a line the parser reads: %v", err)
	}
	for name, text := range map[string]string{
		"another repository": base + "      github.com/example-org/docs-site: [read]\n",
		"an unknown action":  strings.Replace(base, "[read]", "[deploy]", 1),
		"push_default":       base + "    push_default: {\".\": [docs/**]}\n",
	} {
		if _, err := ParseRepoSpec([]byte(text)); err == nil {
			t.Errorf("%s: the parser took it", name)
		}
		if validates(t, schema, text) == nil {
			t.Errorf("%s: the schema took it", name)
		}
	}
}

// The hint a person reads on the forge key says what it sets; the editor shows the description the schema gives that key.
func TestTheRepoSpecSchemaHintsWhatPromptsForgeSets(t *testing.T) {
	raw, err := json.Marshal(RepoSpecSchema())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	node := doc
	for _, key := range []string{"prompts", "permissions", "forge"} {
		props, _ := node["properties"].(map[string]any)
		next, ok := props[key].(map[string]any)
		if !ok {
			t.Fatalf("the schema has no %q under prompts.permissions", key)
		}
		node = next
	}
	if hint, _ := node["description"].(string); !strings.Contains(hint, "starts with") {
		t.Errorf("the hint on prompts.permissions.forge is %q, want it to say what a prompt starts with", hint)
	}
}
