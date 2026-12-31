package testimpact

import (
	"reflect"
	"testing"
)

const sample = `diff --git a/x.go b/x.go
--- a/x.go
+++ b/x.go
@@ -3,2 +3,3 @@ func a() {
-	one
-	two
+	uno
+	dos
+	tres
@@ -10,0 +12,2 @@ func b() {
+	added
+	lines
@@ -20 +24,0 @@ func c() {
-	gone
`

func TestParseHunksReadsCountsAndRemovedText(t *testing.T) {
	t.Parallel()
	hs := ParseHunks(sample)
	if len(hs) != 3 {
		t.Fatalf("got %d hunks", len(hs))
	}
	if hs[0].OldStart != 3 || hs[0].OldCount != 2 || hs[0].NewStart != 3 || hs[0].NewCount != 3 || !reflect.DeepEqual(hs[0].Removed, []string{"\tone", "\ttwo"}) {
		t.Fatalf("first hunk %+v", hs[0])
	}
	if hs[1].OldCount != 0 || hs[1].NewCount != 2 || hs[2].OldCount != 1 || hs[2].NewCount != 0 {
		t.Fatalf("hunks %+v", hs)
	}
}

func TestAPureInsertionTouchesTheLinesOnEitherSide(t *testing.T) {
	t.Parallel()
	if got := (Hunk{OldStart: 10, OldCount: 0}).OldLines(); !reflect.DeepEqual(got, []int{10, 11}) {
		t.Fatalf("got %v", got)
	}
	if got := (Hunk{OldStart: 3, OldCount: 2}).OldLines(); !reflect.DeepEqual(got, []int{3, 4}) {
		t.Fatalf("got %v", got)
	}
}

func TestTranslateCarriesALineAcrossTheHunksAbove(t *testing.T) {
	t.Parallel()
	hs := ParseHunks(sample)
	cases := []struct {
		line, want int
		ok         bool
	}{{1, 1, true}, {3, 0, false}, {5, 6, true}, {10, 0, false}, {15, 18, true}, {20, 0, false}, {30, 32, true}}
	for _, c := range cases {
		got, ok := Translate(hs, c.line)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("line %d: got %d %v, want %d %v", c.line, got, ok, c.want, c.ok)
		}
	}
}
