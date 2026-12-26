package yamlfile

import (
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
