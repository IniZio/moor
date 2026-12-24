package domain

import "testing"

// hiddenDiff is a diff whose new text holds a kept line on line 1 and added on line 2, with a removed line between them
// that the new text does not hold.
func hiddenDiff(added string) []DiffLine {
	return []DiffLine{{Kind: DiffSame, Text: "rules:"}, {Kind: DiffRemoved, Text: "  a: 1"}, {Kind: DiffAdded, Text: added}, {Kind: DiffSame, Text: "  b: 2"}}
}

func TestEveryCharacterThatShowsPassesOnALineAProposalAdds(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]string{
		"a tab": "\t", "a no-break space": string(rune(0xa0)), "an ideographic space": string(rune(0x3000)), "Chinese text": "修正錯字", "an emoji": "🚀",
	} {
		if got := HiddenAddedLine(hiddenDiff("  a: x" + s + "y")); got != 0 {
			t.Errorf("%s: refused on line %d, want it to pass", name, got)
		}
	}
}

func TestAHiddenCharacterOnALineAProposalAddsIsFoundOnItsLineInTheNewText(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]rune{
		"a zero width space": 0x200b, "a right-to-left override": 0x202e, "a byte order mark": 0xfeff, "a backspace": 0x08, "a line separator": 0x2028,
	} {
		if got := HiddenAddedLine(hiddenDiff("  a: x" + string(r) + "y")); got != 2 {
			t.Errorf("%s: line %d, want 2", name, got)
		}
	}
}

func TestAHiddenCharacterOnALineAProposalKeepsOrRemovesIsNotTheProposals(t *testing.T) {
	t.Parallel()
	diff := []DiffLine{{Kind: DiffSame, Text: "name: a" + string(rune(0x200b)) + "b"}, {Kind: DiffRemoved, Text: "  a: " + string(rune(0x202e)) + "1"}, {Kind: DiffAdded, Text: "  a: 2"}}
	if got := HiddenAddedLine(diff); got != 0 {
		t.Errorf("refused on line %d, want a proposal that adds no hidden character to pass", got)
	}
}
