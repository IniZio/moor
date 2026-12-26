package web

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/terms"
)

// termsRoot is the repository root, which the terms check reads TERMS.md and the files of from.
const termsRoot = "../.."

// TestTermsAllowNamesTexts fails when an allow entry's fragment is one bare word, which would let the word pass anywhere
// in its file, and not the one text it was written for.
func TestTermsAllowNamesTexts(t *testing.T) {
	t.Parallel()
	bare, err := terms.BareWords(termsRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range bare {
		t.Error(p)
	}
}

// TestPortalTextKeepsRetiredTermsOut fails when text a person or an agent reads uses a word TERMS.md retires. make terms
// runs the same check in seconds.
func TestPortalTextKeepsRetiredTermsOut(t *testing.T) {
	problems, err := terms.Check(termsRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	if t.Failed() {
		t.Log(terms.Hint)
	}
}

// termsRead returns each text the terms check reads.
func termsRead(t *testing.T) map[string]bool {
	read := map[string]bool{}
	for _, f := range terms.Files(termsRoot) {
		if err := terms.Scan(termsRoot, f, func(_ int, s string) { read[s] = true }); err != nil {
			t.Fatal(err)
		}
	}
	return read
}

// termsHints returns every string under a key named description, which an editor shows as a hint.
func termsHints(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		if d, ok := v["description"].(string); ok {
			out = append(out, d)
		}
		for _, x := range v {
			out = append(out, termsHints(x)...)
		}
	case []any:
		for _, x := range v {
			out = append(out, termsHints(x)...)
		}
	}
	return out
}

// termsSchemaHints returns the hints of each schema file an editor loads, by file.
func termsSchemaHints(t *testing.T) map[string][]string {
	files, _ := filepath.Glob("static/schema/*.schema.json")
	if len(files) == 0 {
		t.Fatal("no file matches static/schema/*.schema.json")
	}
	out := map[string][]string{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[f] = termsHints(doc)
	}
	return out
}

// TestTheTermsCheckReadsEveryEditorHint fails when a description of a schema file is a text the terms check never reads.
func TestTheTermsCheckReadsEveryEditorHint(t *testing.T) {
	t.Parallel()
	read := termsRead(t)
	byFile := termsSchemaHints(t)
	total, unread := 0, 0
	for _, f := range slices.Sorted(maps.Keys(byFile)) {
		total += len(byFile[f])
		for _, h := range byFile[f] {
			if !read[h] {
				unread++
				t.Errorf("internal/web/%s: the terms check never reads the hint %q", f, h)
			}
		}
	}
	if unread > 0 {
		t.Log("Write the hint as a jsonschema_description tag or a string literal in a file termsFiles lists, with two words or more, or add its file to termsFiles.")
	}
	if total == 0 {
		t.Error("the schema files hold no hint. Run make generate, then check that termsHints still finds the description keys.")
	}
}
