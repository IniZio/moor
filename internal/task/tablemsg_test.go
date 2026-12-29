package task_test

import (
	"fmt"
	"strings"
	"testing"
)

// tableMismatch says where a printed table leaves the one pinned in the test, so a change that moved a row is not
// found by reading every row, and how to write the new table out.
func tableMismatch(name, pinned, outEnv, want, got string) string {
	w, g := strings.Split(strings.TrimSuffix(want, "\n"), "\n"), strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	first, differ := 0, 0
	for i := range max(len(w), len(g)) {
		if i < len(w) && i < len(g) && w[i] == g[i] {
			continue
		}
		if differ == 0 {
			first = i
		}
		differ++
	}
	line := func(s []string) string {
		if first < len(s) {
			return s[first]
		}
		return "(no line)"
	}
	return fmt.Sprintf("%s differs from %s, first at line %d, %d lines differ:\nwant %s\ngot  %s\nRun again with %s=<file> to write the whole table there, then paste it into %s.",
		name, pinned, first+1, differ, line(w), line(g), outEnv, pinned)
}

func TestATableMismatchNamesTheFirstLineThatDiffersAndHowToPinTheNewOne(t *testing.T) {
	msg := tableMismatch("the review table", "wantReviewTable", "REVIEW_TABLE_OUT", "a\nb\nc\nd\n", "a\nB\nc\nD\ne\n")
	for _, want := range []string{"the review table differs from wantReviewTable", "line 2", "want b", "got  B", "3 lines differ", "REVIEW_TABLE_OUT=<file>"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}
