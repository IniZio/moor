package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

const settingsFormDoc = `# Owned by the platform team.
harness: claude # kept as typed
experiments:
  launcher:
    field: harness
    arms: {claude: 50, grok: 50}
rules:
  npm:
    # Reads only.
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
`

func readBack(t *testing.T, text string) string {
	t.Helper()
	doc, err := yamlfile.ParseSettings([]byte(text))
	if err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	return doc.Settings().Harness
}

func TestTheGeneralFormChangesTheAgentAndKeepsEverythingElse(t *testing.T) {
	t.Parallel()
	out, err := yamlfile.ApplyGeneralForm([]byte(settingsFormDoc), "grok")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{"# Owned by the platform team.", "harness: grok # kept as typed", "arms: {claude: 50, grok: 50}", "# Reads only.", `allow: ["GET /**"]`} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if agent := readBack(t, got); agent != "grok" {
		t.Fatalf("agent read back %q:\n%s", agent, got)
	}
}

func TestTheGeneralFormWithNoChangeGivesTheDocumentBackAsTyped(t *testing.T) {
	t.Parallel()
	bare := "rules:\n  npm:\n    hosts: [registry.npmjs.org]\n    allow: \"*\"\n"
	for _, doc := range []string{settingsFormDoc, bare, ""} {
		out, err := yamlfile.ApplyGeneralForm([]byte(doc), "claude")
		if err != nil || string(out) != doc {
			t.Fatalf("changed %q: %v\n%s", doc, err, out)
		}
	}
}
