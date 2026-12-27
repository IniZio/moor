package web

import (
	"strings"
	"testing"
)

// proposalWords are words people write every day, each with a character that prints nothing or moves the cursor.
var proposalWords = []struct{ name, words string }{
	{"a ZWJ emoji", "Fonts for the \U0001f469\u200d\U0001f4bb team"},
	{"a family emoji", "For the \U0001f468\u200d\U0001f469\u200d\U0001f467\u200d\U0001f466 page"},
	{"the rainbow flag", "Pride banner \U0001f3f3\ufe0f\u200d\U0001f308"},
	{"CRLF", "Allow fonts\r\nThe build fetches them"},
	{"a soft hyphen", "Co\u00adoperate with the CDN"},
	{"a zero-width non-joiner", "Persian \u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"},
	{"Japanese", "\u30d5\u30a9\u30f3\u30c8\u3092\u8a31\u53ef"},
	{"an em dash", "Allow fonts \u2014 the build needs them"},
	{"a tab", "Allow fonts\tnow"},
	{"naive", "A na\u00efve rule"},
}

// A person's agent proposes in ordinary words, and each is accepted as the note's title and reason.
func TestAPersonProposalInOrdinaryWordsIsAccepted(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"))
	for _, w := range proposalWords {
		edits := []map[string]any{{"key": "prompt", "value": "Read " + w.name + "."}}
		text, isErr := asPerson(t, g.portal(t), "mia.session", "propose", map[string]any{"task": "project-map", "note": w.words + "\n" + w.words, "edits": edits})
		if isErr || !strings.HasPrefix(text, "Proposed a change to saved task project-map") {
			t.Errorf("%s: error %v, %q; want the proposal accepted", w.name, isErr, text)
		}
	}
	if len(g.asks.list) != len(proposalWords) {
		t.Errorf("%d proposals kept, want %d", len(g.asks.list), len(proposalWords))
	}
}
