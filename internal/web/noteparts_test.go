package web

import (
	"slices"
	"testing"
)

func TestANoteSplitsIntoItsTitleAndItsReason(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, head string
		reason           []string
	}{
		{"one line", "Open the files host", "Open the files host", nil},
		{"two lines", "Open the files host\nThe report links files kept there", "Open the files host", []string{"The report links files kept there"}},
		{"blank lines between and after", "Open the files host\n\nThe report links files.\n\n  \nIt reads them once a day.\n\n", "Open the files host", []string{"The report links files.", "It reads them once a day."}},
		{"blank lines before the title", "\n\n  Open the files host\nBecause of the report", "Open the files host", []string{"Because of the report"}},
		{"a question mark stays in the title", "Why open it? The report needs it\nIt links files", "Why open it? The report needs it", []string{"It links files"}},
		{"each later line is trimmed", "Title\n   indented reason   \r\nnext", "Title", []string{"indented reason", "next"}},
		{"empty", "  \n ", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			head, reason := noteParts(tc.text)
			if head != tc.head || !slices.Equal(reason, tc.reason) {
				t.Errorf("noteParts(%q) = %q, %q; want %q, %q", tc.text, head, reason, tc.head, tc.reason)
			}
		})
	}
}
