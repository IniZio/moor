package taskspec

import "testing"

func TestMergeKeepsSeparateChangesOfBothSides(t *testing.T) {
	const base = "a\nb\nc\nd\ne\n"
	tests := []struct {
		name         string
		ours, theirs string
		want         string
		wantClean    bool
	}{
		{"both sides changed lines apart", "a\nB\nc\nd\ne\n", "a\nb\nc\nd\nE\n", "a\nB\nc\nd\nE\n", true},
		{"theirs removed a line ours left", "a\nB\nc\nd\ne\n", "a\nb\nc\ne\n", "a\nB\nc\ne\n", true},
		{"ours added a line theirs left", "a\nb\nc\nnew\nd\ne\n", "a\nb\nc\nd\nE\n", "a\nb\nc\nnew\nd\nE\n", true},
		{"ours changed nothing", base, "a\nb\nC\nd\ne\n", "a\nb\nC\nd\ne\n", true},
		{"theirs changed nothing", "a\nb\nC\nd\ne\n", base, "a\nb\nC\nd\ne\n", true},
		{"both made the same change", "a\nB\nc\nd\ne\n", "a\nB\nc\nd\ne\n", "a\nB\nc\nd\ne\n", true},
		{"both changed the same line differently", "a\nB1\nc\nd\ne\n", "a\nB2\nc\nd\ne\n", "", false},
		{"ours changed a line theirs removed", "a\nB\nc\nd\ne\n", "a\nc\nd\ne\n", "", false},
		{"changes on touching lines", "a\nB\nc\nd\ne\n", "a\nb\nC\nd\ne\n", "", false},
		{"both added a line at the same place", "a\nx\nb\nc\nd\ne\n", "a\ny\nb\nc\nd\ne\n", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, clean := merge(base, tc.ours, tc.theirs)
			if clean != tc.wantClean || got != tc.want {
				t.Errorf("merge gave %q, clean %v; want %q, clean %v", got, clean, tc.want, tc.wantClean)
			}
		})
	}
}

func TestMergeKeepsAFinalLineWithNoNewlineWhole(t *testing.T) {
	got, clean := merge("a\nb\nc", "A\nb\nc", "a\nb\nC")
	if !clean || got != "A\nb\nC" {
		t.Errorf("merge gave %q, clean %v", got, clean)
	}
}
