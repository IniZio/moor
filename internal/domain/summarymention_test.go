package domain

import "testing"

func TestWritesMentionIsTheRuleOfTheSummary(t *testing.T) {
	for text, want := range map[string]bool{
		"":                     false,
		"no login here":        false,
		"Mail bob@example.com": false,
		"@ghost":               true,
		"Ask @ghost.":          true,
		"Ask (@ghost)":         true,
		"Ask @service:nightly": true,
		"Ask @ana-":            true,
		"an @ alone":           false,
	} {
		if got := WritesMention(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}
